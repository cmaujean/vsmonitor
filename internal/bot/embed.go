// Package bot posts and maintains the Discord status message.
package bot

import (
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"vsmonitor/internal/monitor"
)

// Colours chosen to read at a glance: green healthy, amber needs attention,
// red down, grey unknown.
const (
	colourUp      = 0x43B581
	colourWarn    = 0xFAA61A
	colourDown    = 0xF04747
	colourUnknown = 0x747F8D
)

func colourFor(state monitor.State) int {
	switch state {
	case monitor.StateUp:
		return colourUp
	case monitor.StateNotAdvertising, monitor.StateStaleListing:
		return colourWarn
	case monitor.StateDown:
		return colourDown
	default:
		return colourUnknown
	}
}

func indicatorFor(state monitor.State) string {
	switch state {
	case monitor.StateUp:
		return "🟢"
	case monitor.StateNotAdvertising, monitor.StateStaleListing:
		return "🟠"
	case monitor.StateDown:
		return "🔴"
	default:
		return "⚪"
	}
}

// BuildEmbed renders a status as the Discord message body.
//
// displayName is used when the server is not advertised, because the real
// name is only published by the master server.
func BuildEmbed(status monitor.Status, host string, port int, displayName string) *discordgo.MessageEmbed {
	name := strings.TrimSpace(displayName)
	if status.Listing != nil && strings.TrimSpace(status.Listing.Name) != "" {
		name = strings.TrimSpace(status.Listing.Name)
	}
	if name == "" {
		name = fmt.Sprintf("%s:%d", host, port)
	}

	embed := &discordgo.MessageEmbed{
		Title:  fmt.Sprintf("%s %s", indicatorFor(status.State), name),
		Color:  colourFor(status.State),
		Footer: &discordgo.MessageEmbedFooter{Text: "vsmonitor"},
		// Discord renders this as a live "x minutes ago" for free.
		Timestamp: status.CheckedAt.Format(time.RFC3339),
		Fields: []*discordgo.MessageEmbedField{
			{Name: "Status", Value: status.Description(), Inline: false},
			{Name: "Address", Value: fmt.Sprintf("`%s:%d`", host, port), Inline: true},
		},
	}

	if status.Listing != nil {
		l := status.Listing
		embed.Fields = append(embed.Fields,
			&discordgo.MessageEmbedField{
				Name:   "Players",
				Value:  fmt.Sprintf("%d / %d", l.Players, l.MaxPlayersInt()),
				Inline: true,
			},
			&discordgo.MessageEmbedField{
				Name:   "Version",
				Value:  orDash(l.GameVersion),
				Inline: true,
			},
		)

		var flags []string
		if l.HasPassword {
			flags = append(flags, "🔒 Password")
		}
		if l.Whitelisted {
			flags = append(flags, "📋 Whitelist")
		}
		if len(l.Mods) > 0 {
			flags = append(flags, fmt.Sprintf("🧩 %d mods", len(l.Mods)))
		}
		if len(flags) > 0 {
			embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
				Name:   "Details",
				Value:  strings.Join(flags, " · "),
				Inline: false,
			})
		}
	} else {
		// Player counts come from the master server listing, so say so rather
		// than showing a misleading 0/0.
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:   "Players",
			Value:  "Unavailable (not listed)",
			Inline: true,
		})
	}

	// Always show both raw signals. This is what makes an ambiguous state
	// diagnosable without digging through logs.
	embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
		Name:   "Signals",
		Value:  signalLine(status),
		Inline: false,
	})

	if status.Err != nil {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:   "Master server error",
			Value:  truncate(status.Err.Error(), 1000),
			Inline: false,
		})
	}

	return embed
}

func signalLine(status monitor.Status) string {
	listed := "❌ not advertised"
	if status.Listed {
		listed = "✅ advertised"
	}
	if status.Err != nil {
		listed = "⚠️ master server unreachable"
	}

	reachable := "❌ port closed"
	if status.Reachable {
		reachable = fmt.Sprintf("✅ port open (%dms)", status.Latency.Milliseconds())
	}

	return fmt.Sprintf("Master server: %s\nDirect probe: %s", listed, reachable)
}

// AlertMessage is the one-line notice posted when the state changes.
func AlertMessage(previous, current monitor.Status, host string, port int, mention string) string {
	var b strings.Builder
	if m := strings.TrimSpace(mention); m != "" {
		b.WriteString(m)
		b.WriteString(" ")
	}

	b.WriteString(fmt.Sprintf("%s `%s:%d` — %s",
		indicatorFor(current.State), host, port, current.Description()))

	if previous.State != "" {
		b.WriteString(fmt.Sprintf(" (was: %s)", previous.Description()))
	}

	return b.String()
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}
