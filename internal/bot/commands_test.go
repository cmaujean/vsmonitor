package bot

import (
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"vsmonitor/internal/store"
)

func TestSplitAddress(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		port     int
		wantHost string
		wantPort int
	}{
		{"plain host keeps the given port", "vs.example.com", 27504, "vs.example.com", 27504},

		// Addresses are usually written host:port, so accept that in the host
		// field rather than rejecting it.
		{"host:port is split", "vs.example.com:27504", 0, "vs.example.com", 27504},
		{"ip:port is split", "198.51.100.10:27504", 0, "198.51.100.10", 27504},
		{"whitespace is trimmed", " vs.example.com : 27504 ", 0, "vs.example.com", 27504},

		// An explicitly supplied port is the more deliberate signal.
		{"explicit port wins", "vs.example.com:1111", 27504, "vs.example.com", 27504},

		{"no port yields zero", "vs.example.com", 0, "vs.example.com", 0},
		{"non-numeric suffix is left alone", "vs.example.com:abc", 0, "vs.example.com:abc", 0},
		// IPv6 literals contain several colons and must not be mangled.
		{"ipv6 is left alone", "2001:db8::1", 42420, "2001:db8::1", 42420},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, port := splitAddress(tt.host, tt.port)
			if host != tt.wantHost || port != tt.wantPort {
				t.Errorf("splitAddress(%q, %d) = %q, %d; want %q, %d",
					tt.host, tt.port, host, port, tt.wantHost, tt.wantPort)
			}
		})
	}
}

// interaction builds a slash-command interaction in a channel.
func interaction(channelID string) *discordgo.InteractionCreate {
	return &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			GuildID:   "g1",
			ChannelID: channelID,
		},
	}
}

func options(pairs ...any) map[string]*discordgo.ApplicationCommandInteractionDataOption {
	byName := map[string]*discordgo.ApplicationCommandInteractionDataOption{}
	for i := 0; i+1 < len(pairs); i += 2 {
		name := pairs[i].(string)
		option := &discordgo.ApplicationCommandInteractionDataOption{Name: name}
		switch v := pairs[i+1].(type) {
		case string:
			option.Type = discordgo.ApplicationCommandOptionString
			option.Value = v
		case int:
			option.Type = discordgo.ApplicationCommandOptionInteger
			option.Value = float64(v)
		}
		byName[name] = option
	}
	return byName
}

func TestCommandAdd(t *testing.T) {
	startFakeDiscord(t)
	servers := newTestStore(t)
	b := newTestBot(t, servers)

	reply := b.commandAdd(interaction("chan-1"), options("host", "vs.example.com", "port", 27504))

	if !strings.Contains(reply, "vs.example.com:27504") {
		t.Errorf("reply = %q, want it to confirm the address", reply)
	}

	stored := servers.ListChannel("chan-1")
	if len(stored) != 1 {
		t.Fatalf("stored %d servers, want 1", len(stored))
	}
	if stored[0].Host != "vs.example.com" || stored[0].Port != 27504 {
		t.Errorf("stored %+v, want vs.example.com:27504", stored[0])
	}
	if stored[0].GuildID != "g1" {
		t.Errorf("stored guild %q, want the interaction's guild", stored[0].GuildID)
	}
}

func TestCommandAddDefaultsThePort(t *testing.T) {
	startFakeDiscord(t)
	servers := newTestStore(t)
	b := newTestBot(t, servers)

	b.commandAdd(interaction("chan-1"), options("host", "vs.example.com"))

	if got := servers.ListChannel("chan-1")[0].Port; got != 42420 {
		t.Errorf("port = %d, want the Vintage Story default 42420", got)
	}
}

func TestCommandAddAcceptsHostPort(t *testing.T) {
	startFakeDiscord(t)
	servers := newTestStore(t)
	b := newTestBot(t, servers)

	b.commandAdd(interaction("chan-1"), options("host", "198.51.100.10:27504"))

	stored := servers.ListChannel("chan-1")[0]
	if stored.Host != "198.51.100.10" || stored.Port != 27504 {
		t.Errorf("stored %+v, want the address split into host and port", stored)
	}
}

func TestCommandAddRejectsDuplicates(t *testing.T) {
	startFakeDiscord(t)
	servers := newTestStore(t)
	b := newTestBot(t, servers)

	b.commandAdd(interaction("chan-1"), options("host", "vs.example.com", "port", 27504))
	reply := b.commandAdd(interaction("chan-1"), options("host", "vs.example.com", "port", 27504))

	if !strings.Contains(reply, "already monitored") {
		t.Errorf("reply = %q, want it to report the duplicate", reply)
	}
	if got := servers.Count(); got != 1 {
		t.Errorf("stored %d servers, want the duplicate rejected", got)
	}
}

func TestCommandAddRequiresAHost(t *testing.T) {
	startFakeDiscord(t)
	b := newTestBot(t, newTestStore(t))

	if reply := b.commandAdd(interaction("chan-1"), options("host", "  ")); !strings.Contains(reply, "host is required") {
		t.Errorf("reply = %q, want it to require a host", reply)
	}
}

func TestCommandRemove(t *testing.T) {
	startFakeDiscord(t)

	server := store.Server{GuildID: "g1", ChannelID: "chan-1", Host: "vs.example.com", Port: 27504, MessageID: "msg-1"}
	servers := newTestStore(t, server)
	b := newTestBot(t, servers)

	reply := b.commandRemove(interaction("chan-1"), options("host", "vs.example.com", "port", 27504))

	if !strings.Contains(reply, "Stopped monitoring") {
		t.Errorf("reply = %q, want confirmation", reply)
	}
	if got := servers.Count(); got != 0 {
		t.Errorf("stored %d servers, want 0", got)
	}
}

func TestCommandRemoveUnknownServer(t *testing.T) {
	startFakeDiscord(t)
	b := newTestBot(t, newTestStore(t))

	reply := b.commandRemove(interaction("chan-1"), options("host", "nope.example.com", "port", 42420))

	if !strings.Contains(reply, "not monitored") {
		t.Errorf("reply = %q, want it to say the server is not monitored", reply)
	}
}

func TestCommandRemoveIsScopedToTheChannel(t *testing.T) {
	startFakeDiscord(t)

	server := store.Server{GuildID: "g1", ChannelID: "chan-1", Host: "vs.example.com", Port: 27504}
	servers := newTestStore(t, server)
	b := newTestBot(t, servers)

	// Running /vs remove in a different channel must not remove someone
	// else's monitored server.
	reply := b.commandRemove(interaction("chan-2"), options("host", "vs.example.com", "port", 27504))

	if !strings.Contains(reply, "not monitored") {
		t.Errorf("reply = %q, want it scoped to the channel", reply)
	}
	if got := servers.Count(); got != 1 {
		t.Errorf("stored %d servers, want the other channel's entry untouched", got)
	}
}

func TestCommandList(t *testing.T) {
	startFakeDiscord(t)

	first := store.Server{GuildID: "g1", ChannelID: "chan-1", Host: "a.example.com", Port: 42420, LastState: "up"}
	second := store.Server{GuildID: "g1", ChannelID: "chan-1", Host: "b.example.com", Port: 27504, DisplayName: "Client"}
	other := store.Server{GuildID: "g1", ChannelID: "chan-2", Host: "c.example.com", Port: 42420}

	b := newTestBot(t, newTestStore(t, first, second, other))

	reply := b.commandList(interaction("chan-1"))

	for _, want := range []string{"a.example.com:42420", "up", "b.example.com:27504", "Client"} {
		if !strings.Contains(reply, want) {
			t.Errorf("reply = %q, want it to mention %q", reply, want)
		}
	}
	// Only this channel's servers.
	if strings.Contains(reply, "c.example.com") {
		t.Errorf("reply = %q, want it scoped to the channel", reply)
	}
	// A server that has not been checked yet has no state to report.
	if !strings.Contains(reply, "pending") {
		t.Errorf("reply = %q, want unchecked servers marked pending", reply)
	}
}

func TestCommandListEmpty(t *testing.T) {
	startFakeDiscord(t)
	b := newTestBot(t, newTestStore(t))

	if reply := b.commandList(interaction("chan-1")); !strings.Contains(reply, "No servers") {
		t.Errorf("reply = %q, want it to say nothing is monitored", reply)
	}
}

func TestCommandDefinitionIsRestrictedToManagers(t *testing.T) {
	definition := commandDefinition()

	if definition.Name != CommandName {
		t.Errorf("command name = %q, want %q", definition.Name, CommandName)
	}
	// Anyone being able to point the bot at arbitrary hosts would make it a
	// convenient port scanner.
	if definition.DefaultMemberPermissions == nil || *definition.DefaultMemberPermissions != discordgo.PermissionManageServer {
		t.Error("command is not restricted to members who can manage the server")
	}

	var names []string
	for _, option := range definition.Options {
		names = append(names, option.Name)
	}
	for _, want := range []string{"add", "remove", "list"} {
		if !contains(names, want) {
			t.Errorf("subcommands = %v, want one named %q", names, want)
		}
	}
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}
