package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"vsmonitor/internal/config"
	"vsmonitor/internal/monitor"
	"vsmonitor/internal/store"
)

// maxConcurrentChecks bounds how many servers are probed at once, so a large
// list cannot open hundreds of sockets simultaneously.
const maxConcurrentChecks = 8

// Bot keeps a Discord status message up to date for every monitored server,
// and serves the slash commands that add and remove them.
type Bot struct {
	cfg     config.Config
	servers *store.Store
	master  *monitor.MasterServer
	checker monitor.Checker
	session *discordgo.Session
	logger  *log.Logger

	// applicationID is the bot's own user id, which doubles as the application
	// id used to build its invite link and register commands.
	applicationID string

	mu             sync.Mutex
	warnedNoAccess map[string]bool
}

// New authenticates with Discord and prepares the bot. Call Close when done.
func New(cfg config.Config, servers *store.Store, logger *log.Logger) (*Bot, error) {
	session, err := discordgo.New("Bot " + cfg.DiscordToken)
	if err != nil {
		return nil, fmt.Errorf("creating discord session: %w", err)
	}

	// Fail fast on a bad token rather than on the first status update.
	user, err := session.User("@me")
	if err != nil {
		if isUnauthorized(err) {
			return nil, fmt.Errorf("discord rejected the bot token; check discord_token (or %s)", config.EnvToken)
		}
		return nil, fmt.Errorf("authenticating with discord: %w", err)
	}
	logger.Printf("authenticated as %s (%s)", user.Username, user.ID)

	b := &Bot{
		cfg:            cfg,
		servers:        servers,
		master:         monitor.NewMasterServer(cfg.MasterServerURL, cfg.MasterTimeout()),
		checker:        monitor.Checker{Prober: monitor.Prober{Timeout: cfg.ProbeTimeout()}},
		session:        session,
		logger:         logger,
		applicationID:  user.ID,
		warnedNoAccess: map[string]bool{},
	}

	b.preflight()

	session.AddHandler(b.handleInteraction)
	session.AddHandler(b.handleGuildCreate)

	// Slash commands arrive over the gateway. IntentsGuilds is not privileged
	// and is only needed to learn which guilds to register commands in.
	session.Identify.Intents = discordgo.IntentsGuilds

	return b, nil
}

// Close disconnects from Discord.
func (b *Bot) Close() error {
	return b.session.Close()
}

// preflight reports access problems at startup with a fix, rather than leaving
// them to surface as a 403 on the first update.
//
// None of this is fatal: the bot keeps running and starts working as soon as
// it is invited, without needing a restart.
func (b *Bot) preflight() {
	guilds, err := b.session.UserGuilds(1, "", "", false)
	if err != nil {
		b.logger.Printf("warning: could not check which servers the bot is in: %v", err)
	} else if len(guilds) == 0 {
		b.warnNoGuilds()
		return
	}

	checked := map[string]bool{}
	for _, server := range b.servers.List() {
		if checked[server.ChannelID] {
			continue
		}
		checked[server.ChannelID] = true

		if _, err := b.session.Channel(server.ChannelID); err != nil && isAccessDenied(err) {
			b.warnNoAccess(server.ChannelID)
		}
	}
}

// warnNoGuilds explains that the bot has not been added to any Discord server.
func (b *Bot) warnNoGuilds() {
	for _, line := range strings.Split(noGuildsHelp(b.applicationID), "\n") {
		b.logger.Print(line)
	}
}

// handleGuildCreate registers the slash commands as soon as the bot sees a
// guild, which also covers being invited while already running.
func (b *Bot) handleGuildCreate(_ *discordgo.Session, g *discordgo.GuildCreate) {
	if err := b.registerCommands(g.ID); err != nil {
		b.logger.Printf("warning: %v", err)
		return
	}
	b.logger.Printf("registered /%s in %s (%s)", CommandName, g.Name, g.ID)
}

// Run connects to Discord and polls every monitored server until ctx is done.
func (b *Bot) Run(ctx context.Context) error {
	if err := b.session.Open(); err != nil {
		return fmt.Errorf("connecting to discord: %w", err)
	}

	if b.servers.Count() == 0 {
		b.logger.Printf("no servers monitored yet; add one with /%s add", CommandName)
	} else {
		b.logger.Printf("monitoring %d server(s) every %s", b.servers.Count(), b.cfg.PollInterval())
	}

	ticker := time.NewTicker(b.cfg.PollInterval())
	defer ticker.Stop()

	b.tick(ctx)

	for {
		select {
		case <-ctx.Done():
			b.logger.Print("shutting down")
			return nil
		case <-ticker.C:
			b.tick(ctx)
		}
	}
}

// tick checks every monitored server against a single master server fetch.
func (b *Bot) tick(ctx context.Context) {
	servers := b.servers.List()
	if len(servers) == 0 {
		return
	}

	// One fetch answers the advertised signal for every server.
	snapshot := b.master.Take(ctx)
	if snapshot.Err != nil {
		b.logger.Printf("master server fetch failed: %v", snapshot.Err)
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, maxConcurrentChecks)

	for _, server := range servers {
		wg.Add(1)
		go func(server store.Server) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()

			b.process(ctx, snapshot, server)
		}(server)
	}

	wg.Wait()
}

// checkOne checks a single server immediately, taking its own snapshot. Used
// when a server is added so the channel does not sit empty until the next poll.
func (b *Bot) checkOne(server store.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), b.cfg.MasterTimeout()+b.cfg.ProbeTimeout())
	defer cancel()

	b.process(ctx, b.masterFor(server).Take(ctx), server)
}

// masterFor returns the master server client for a server, honouring a
// per-server override.
func (b *Bot) masterFor(server store.Server) *monitor.MasterServer {
	if strings.TrimSpace(server.MasterServerURL) == "" {
		return b.master
	}
	return monitor.NewMasterServer(server.MasterServerURL, b.cfg.MasterTimeout())
}

// process checks one server, updates its message, and alerts on a transition.
func (b *Bot) process(ctx context.Context, snapshot monitor.Snapshot, server store.Server) {
	// A server pointed at a different master server cannot use the shared
	// snapshot, so take its own.
	if strings.TrimSpace(server.MasterServerURL) != "" {
		snapshot = b.masterFor(server).Take(ctx)
	}

	status := b.checker.Check(ctx, snapshot, server.Host, server.Port)

	b.logger.Printf("%s state=%s listed=%t reachable=%t latency=%dms",
		server.Address(), status.State, status.Listed, status.Reachable, status.Latency.Milliseconds())

	messageID, err := b.publish(server, status)
	if err != nil {
		b.logger.Printf("%s: updating status message: %v", server.Address(), err)
		if isAccessDenied(err) {
			b.warnNoAccess(server.ChannelID)
		}
		return
	}
	b.clearAccessWarning(server.ChannelID)

	previous := monitor.Status{State: monitor.State(server.LastState)}
	changed := server.LastState != string(status.State)

	// Never alert on the first observation: there is no transition to report,
	// and a restart would otherwise always announce something.
	if changed && b.cfg.AlertOnChange && server.LastState != "" {
		message := AlertMessage(previous, status, server.Host, server.Port, b.cfg.AlertMention)
		if _, err := b.session.ChannelMessageSend(server.ChannelID, message); err != nil {
			b.logger.Printf("%s: sending alert: %v", server.Address(), err)
		}
	}

	if changed || messageID != server.MessageID {
		server.MessageID = messageID
		server.LastState = string(status.State)
		if err := b.servers.Update(server); err != nil && !errors.Is(err, store.ErrNotFound) {
			b.logger.Printf("%s: saving state: %v", server.Address(), err)
		}
	}
}

// publish edits the server's existing status message, posting a new one if
// there is no usable message to edit. It returns the live message id.
func (b *Bot) publish(server store.Server, status monitor.Status) (string, error) {
	embed := BuildEmbed(status, server.Host, server.Port, server.DisplayName)

	if server.MessageID != "" {
		_, err := b.session.ChannelMessageEditEmbed(server.ChannelID, server.MessageID, embed)
		if err == nil {
			return server.MessageID, nil
		}
		// The message was deleted. Fall through and post a replacement.
		if !isMissingMessage(err) {
			return server.MessageID, err
		}
		b.logger.Printf("%s: status message is gone, posting a new one", server.Address())
	}

	message, err := b.session.ChannelMessageSendEmbed(server.ChannelID, embed)
	if err != nil {
		return "", err
	}
	return message.ID, nil
}

func isMissingMessage(err error) bool {
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) {
		return false
	}
	if restErr.Message != nil {
		switch restErr.Message.Code {
		case discordgo.ErrCodeUnknownMessage, discordgo.ErrCodeUnknownChannel:
			return true
		}
	}
	// Some responses arrive as a bare 404 without a structured error code.
	return restErr.Response != nil && restErr.Response.StatusCode == 404
}

// warnNoAccess logs the invite link, at most once per channel per run of
// failures, so a long outage does not fill the log with the same block.
func (b *Bot) warnNoAccess(channelID string) {
	b.mu.Lock()
	already := b.warnedNoAccess[channelID]
	b.warnedNoAccess[channelID] = true
	b.mu.Unlock()

	if already {
		return
	}

	for _, line := range strings.Split(accessHelp(b.applicationID, channelID), "\n") {
		b.logger.Print(line)
	}
}

func (b *Bot) clearAccessWarning(channelID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.warnedNoAccess, channelID)
}

// FormatStatus renders a status for the console, used by -check.
func FormatStatus(status monitor.Status, host string, port int) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s:%d\n", host, port)
	fmt.Fprintf(&b, "  state:      %s (%s)\n", status.State, status.Description())
	fmt.Fprintf(&b, "  advertised: %t\n", status.Listed)
	fmt.Fprintf(&b, "  port open:  %t (%dms)\n", status.Reachable, status.Latency.Milliseconds())

	if status.Listing != nil {
		l := status.Listing
		fmt.Fprintf(&b, "  name:       %s\n", l.Name)
		fmt.Fprintf(&b, "  players:    %d / %d\n", l.Players, l.MaxPlayersInt())
		fmt.Fprintf(&b, "  version:    %s\n", l.GameVersion)
		fmt.Fprintf(&b, "  password:   %t\n", l.HasPassword)
		fmt.Fprintf(&b, "  whitelist:  %t\n", l.Whitelisted)
		fmt.Fprintf(&b, "  mods:       %d\n", len(l.Mods))
	}
	if status.Err != nil {
		fmt.Fprintf(&b, "  master err: %v\n", status.Err)
	}

	return b.String()
}
