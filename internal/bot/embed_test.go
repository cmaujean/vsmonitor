package bot

import (
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"vsmonitor/internal/monitor"
)

func TestBuildEmbedUsesListingName(t *testing.T) {
	status := monitor.Status{
		State: monitor.StateUp, Listed: true, Reachable: true,
		Latency:   12 * time.Millisecond,
		CheckedAt: time.Now(),
		Listing: &monitor.Listing{
			Name: "mants PVE VS Serv", Players: 3, MaxPlayers: "8",
			GameVersion: "1.22.6", HasPassword: true,
		},
	}

	embed := BuildEmbed(status, "198.51.100.10", 27504, "fallback")

	if !strings.Contains(embed.Title, "mants PVE VS Serv") {
		t.Errorf("Title = %q, want the advertised name", embed.Title)
	}
	if embed.Color != colourUp {
		t.Errorf("Color = %#x, want the up colour %#x", embed.Color, colourUp)
	}
	if got := fieldValue(embed.Fields, "Players"); got != "3 / 8" {
		t.Errorf("Players = %q, want \"3 / 8\"", got)
	}
	if details := fieldValue(embed.Fields, "Details"); !strings.Contains(details, "Password") {
		t.Errorf("Details = %q, want it to mention the password flag", details)
	}
}

func TestBuildEmbedWithoutListing(t *testing.T) {
	// Reachable but unadvertised: the name and player count are unknowable,
	// so the embed must fall back rather than invent a 0/0.
	status := monitor.Status{
		State: monitor.StateNotAdvertising, Reachable: true, CheckedAt: time.Now(),
	}

	embed := BuildEmbed(status, "198.51.100.10", 27504, "Client Server")

	if !strings.Contains(embed.Title, "Client Server") {
		t.Errorf("Title = %q, want the configured display name", embed.Title)
	}
	if got := fieldValue(embed.Fields, "Players"); !strings.Contains(got, "Unavailable") {
		t.Errorf("Players = %q, want it to say the count is unavailable", got)
	}
	if embed.Color != colourWarn {
		t.Errorf("Color = %#x, want the warning colour %#x", embed.Color, colourWarn)
	}
}

func TestBuildEmbedAlwaysShowsBothSignals(t *testing.T) {
	status := monitor.Status{State: monitor.StateDown, CheckedAt: time.Now()}

	signals := fieldValue(BuildEmbed(status, "h", 1, "name").Fields, "Signals")
	if !strings.Contains(signals, "Master server:") || !strings.Contains(signals, "Direct probe:") {
		t.Errorf("Signals = %q, want both signals reported", signals)
	}
}

func TestBuildEmbedFallsBackToAddressForName(t *testing.T) {
	status := monitor.Status{State: monitor.StateDown, CheckedAt: time.Now()}

	embed := BuildEmbed(status, "198.51.100.10", 27504, "")
	if !strings.Contains(embed.Title, "198.51.100.10:27504") {
		t.Errorf("Title = %q, want it to fall back to the address", embed.Title)
	}
}

func TestAlertMessage(t *testing.T) {
	previous := monitor.Status{State: monitor.StateUp}
	current := monitor.Status{State: monitor.StateDown}

	got := AlertMessage(previous, current, "198.51.100.10", 27504, "<@&123>")

	for _, want := range []string{"<@&123>", "198.51.100.10:27504", "Offline", "was: Online"} {
		if !strings.Contains(got, want) {
			t.Errorf("AlertMessage() = %q, want it to contain %q", got, want)
		}
	}
}

func TestAlertMessageWithoutMention(t *testing.T) {
	got := AlertMessage(monitor.Status{}, monitor.Status{State: monitor.StateUp}, "h", 1, "")

	if strings.HasPrefix(got, " ") {
		t.Errorf("AlertMessage() = %q, want no leading space when there is no mention", got)
	}
	// No previous state means no "(was: ...)" clause.
	if strings.Contains(got, "was:") {
		t.Errorf("AlertMessage() = %q, want no previous-state clause on the first observation", got)
	}
}

func fieldValue(fields []*discordgo.MessageEmbedField, name string) string {
	for _, f := range fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}
