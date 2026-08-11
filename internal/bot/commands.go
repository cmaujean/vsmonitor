package bot

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"

	"vsmonitor/internal/monitor"
	"vsmonitor/internal/store"
)

// CommandName is the top-level slash command. Subcommands keep the global
// command namespace to a single entry.
const CommandName = "vs"

// manageGuild restricts the commands to members who can manage the server,
// so anyone cannot add arbitrary hosts for the bot to probe.
var manageGuild int64 = discordgo.PermissionManageServer

// commandDefinition describes /vs to Discord.
func commandDefinition() *discordgo.ApplicationCommand {
	return &discordgo.ApplicationCommand{
		Name:                     CommandName,
		Description:              "Monitor Vintage Story servers in this channel",
		DefaultMemberPermissions: &manageGuild,
		Options: []*discordgo.ApplicationCommandOption{
			{
				Name:        "add",
				Description: "Start monitoring a Vintage Story server in this channel",
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name:        "host",
						Description: "Server address, e.g. vs.example.com or 198.51.100.10",
						Type:        discordgo.ApplicationCommandOptionString,
						Required:    true,
					},
					{
						Name:        "port",
						Description: "Game port from serverconfig.json (default 42420)",
						Type:        discordgo.ApplicationCommandOptionInteger,
						Required:    false,
						MinValue:    ptr(1.0),
						MaxValue:    65535,
					},
					{
						Name:        "name",
						Description: "Label to show while the server is not advertised",
						Type:        discordgo.ApplicationCommandOptionString,
						Required:    false,
					},
					{
						Name:        "master_server_url",
						Description: "Self-hosted master server url (MasterserverUrl from serverconfig.json)",
						Type:        discordgo.ApplicationCommandOptionString,
						Required:    false,
					},
				},
			},
			{
				Name:        "remove",
				Description: "Stop monitoring a server in this channel",
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name:        "host",
						Description: "Server address as it was added",
						Type:        discordgo.ApplicationCommandOptionString,
						Required:    true,
					},
					{
						Name:        "port",
						Description: "Game port (default 42420)",
						Type:        discordgo.ApplicationCommandOptionInteger,
						Required:    false,
						MinValue:    ptr(1.0),
						MaxValue:    65535,
					},
				},
			},
			{
				Name:        "list",
				Description: "Show the servers monitored in this channel",
				Type:        discordgo.ApplicationCommandOptionSubCommand,
			},
		},
	}
}

func ptr[T any](v T) *T { return &v }

// registerCommands publishes /vs to a guild. Guild commands appear instantly,
// unlike global ones which can take up to an hour to propagate.
func (b *Bot) registerCommands(guildID string) error {
	_, err := b.session.ApplicationCommandCreate(b.applicationID, guildID, commandDefinition())
	if err != nil {
		return fmt.Errorf("registering /%s in guild %s: %w", CommandName, guildID, err)
	}
	return nil
}

// handleInteraction dispatches a slash command.
func (b *Bot) handleInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}
	data := i.ApplicationCommandData()
	if data.Name != CommandName || len(data.Options) == 0 {
		return
	}

	sub := data.Options[0]
	options := optionMap(sub.Options)

	var response string
	switch sub.Name {
	case "add":
		response = b.commandAdd(i, options)
	case "remove":
		response = b.commandRemove(i, options)
	case "list":
		response = b.commandList(i)
	default:
		response = fmt.Sprintf("Unknown subcommand %q.", sub.Name)
	}

	b.reply(s, i, response)
}

func (b *Bot) commandAdd(i *discordgo.InteractionCreate, options map[string]*discordgo.ApplicationCommandInteractionDataOption) string {
	host := strings.TrimSpace(optionString(options, "host"))
	if host == "" {
		return "A host is required."
	}

	// Accept "host:port" pasted straight from a connect string.
	port := int(optionInt(options, "port", 0))
	if host, port = splitAddress(host, port); port == 0 {
		port = monitor.DefaultPort
	}
	if port < 1 || port > 65535 {
		return "The port must be between 1 and 65535."
	}

	entry := store.Server{
		GuildID:         i.GuildID,
		ChannelID:       i.ChannelID,
		Host:            host,
		Port:            port,
		DisplayName:     strings.TrimSpace(optionString(options, "name")),
		MasterServerURL: strings.TrimSpace(optionString(options, "master_server_url")),
	}

	if err := b.servers.Add(entry); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			return fmt.Sprintf("`%s` is already monitored in this channel.", entry.Address())
		}
		b.logger.Printf("adding %s: %v", entry.Address(), err)
		return "Could not save that server. Check the log for details."
	}

	b.logger.Printf("added %s in channel %s", entry.Address(), entry.ChannelID)

	// Check it straight away so the user sees a status message immediately
	// rather than waiting for the next poll.
	go b.checkOne(entry)

	return fmt.Sprintf("Now monitoring `%s`. The status message will appear shortly.", entry.Address())
}

func (b *Bot) commandRemove(i *discordgo.InteractionCreate, options map[string]*discordgo.ApplicationCommandInteractionDataOption) string {
	host := strings.TrimSpace(optionString(options, "host"))
	if host == "" {
		return "A host is required."
	}

	port := int(optionInt(options, "port", 0))
	if host, port = splitAddress(host, port); port == 0 {
		port = monitor.DefaultPort
	}

	removed, err := b.servers.Remove(i.ChannelID, host, port)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Sprintf("`%s:%d` is not monitored in this channel. Use `/%s list` to see what is.",
				host, port, CommandName)
		}
		b.logger.Printf("removing %s:%d: %v", host, port, err)
		return "Could not remove that server. Check the log for details."
	}

	// Take the status message away with it, so the channel does not keep a
	// stale embed for a server nobody is watching.
	if removed.MessageID != "" {
		if err := b.session.ChannelMessageDelete(removed.ChannelID, removed.MessageID); err != nil {
			b.logger.Printf("deleting status message for %s: %v", removed.Address(), err)
		}
	}

	b.logger.Printf("removed %s from channel %s", removed.Address(), removed.ChannelID)

	return fmt.Sprintf("Stopped monitoring `%s`.", removed.Address())
}

func (b *Bot) commandList(i *discordgo.InteractionCreate) string {
	servers := b.servers.ListChannel(i.ChannelID)
	if len(servers) == 0 {
		return fmt.Sprintf("No servers are monitored in this channel. Add one with `/%s add`.", CommandName)
	}

	var lines []string
	for _, server := range servers {
		state := server.LastState
		if state == "" {
			state = "pending"
		}
		line := fmt.Sprintf("• `%s` — %s", server.Address(), state)
		if name := strings.TrimSpace(server.DisplayName); name != "" {
			line += fmt.Sprintf(" (%s)", name)
		}
		lines = append(lines, line)
	}

	return fmt.Sprintf("Monitored in this channel:\n%s", strings.Join(lines, "\n"))
}

// reply answers the interaction privately, so command output does not clutter
// the channel the status embeds live in.
func (b *Bot) reply(s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: content,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
	if err != nil {
		b.logger.Printf("responding to /%s: %v", CommandName, err)
	}
}

// splitAddress accepts "host:port" in the host field, which is how server
// addresses are usually written and pasted.
func splitAddress(host string, port int) (string, int) {
	// Leave IPv6 literals and already-split values alone.
	if strings.Count(host, ":") != 1 {
		return host, port
	}

	parts := strings.SplitN(host, ":", 2)
	parsed, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return host, port
	}

	// An explicit port option wins over one embedded in the address.
	if port != 0 {
		return strings.TrimSpace(parts[0]), port
	}
	return strings.TrimSpace(parts[0]), parsed
}

func optionMap(options []*discordgo.ApplicationCommandInteractionDataOption) map[string]*discordgo.ApplicationCommandInteractionDataOption {
	byName := make(map[string]*discordgo.ApplicationCommandInteractionDataOption, len(options))
	for _, option := range options {
		byName[option.Name] = option
	}
	return byName
}

func optionString(options map[string]*discordgo.ApplicationCommandInteractionDataOption, name string) string {
	if option, ok := options[name]; ok {
		return option.StringValue()
	}
	return ""
}

func optionInt(options map[string]*discordgo.ApplicationCommandInteractionDataOption, name string, fallback int64) int64 {
	if option, ok := options[name]; ok {
		return option.IntValue()
	}
	return fallback
}
