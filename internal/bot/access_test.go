package bot

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestInviteURL(t *testing.T) {
	got := InviteURL("app-123")

	for _, want := range []string{"client_id=app-123", "scope=bot", "permissions=19456"} {
		if !strings.Contains(got, want) {
			t.Errorf("InviteURL() = %q, want it to contain %q", got, want)
		}
	}
}

func TestRequiredPermissions(t *testing.T) {
	// View Channel + Send Messages + Embed Links. Anything less and the bot
	// cannot post its embed.
	const want = 19456
	if RequiredPermissions != want {
		t.Errorf("RequiredPermissions = %d, want %d", RequiredPermissions, want)
	}
}

func restErrorWith(status int, code int) error {
	return &discordgo.RESTError{
		Response: &http.Response{StatusCode: status},
		Message:  &discordgo.APIErrorMessage{Code: code, Message: "test"},
	}
}

func TestIsAccessDenied(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"missing access", restErrorWith(http.StatusForbidden, discordgo.ErrCodeMissingAccess), true},
		{"unknown channel", restErrorWith(http.StatusNotFound, discordgo.ErrCodeUnknownChannel), true},
		{"missing permissions", restErrorWith(http.StatusForbidden, discordgo.ErrCodeMissingPermissions), true},

		// A bad token is not fixable by an invite, so it must not be reported
		// as an access problem.
		{"unauthorized", restErrorWith(http.StatusUnauthorized, 0), false},
		{"rate limited", restErrorWith(http.StatusTooManyRequests, 0), false},
		{"server error", restErrorWith(http.StatusInternalServerError, 0), false},
		{"plain network error", errors.New("dial tcp: no route to host"), false},
		{"nil", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isAccessDenied(tt.err); got != tt.want {
				t.Errorf("isAccessDenied(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
	}
}

func TestIsUnauthorized(t *testing.T) {
	if !isUnauthorized(restErrorWith(http.StatusUnauthorized, 0)) {
		t.Error("isUnauthorized() = false for a 401, want true")
	}
	if isUnauthorized(restErrorWith(http.StatusForbidden, discordgo.ErrCodeMissingAccess)) {
		t.Error("isUnauthorized() = true for a 403, want false")
	}
}

func TestStartupPrintsInviteLinkWhenNotInAnyServer(t *testing.T) {
	fake := startFakeDiscord(t)
	fake.setNoAccess(true) // also makes /users/@me/guilds report none

	var logs bytes.Buffer
	b, err := newTestBotWithLogger(t, newTestStore(t, monitored("chan-1")), log.New(&logs, "", 0))

	// Not being invited yet must not be fatal: the bot keeps polling and
	// starts working the moment it is invited.
	if err != nil {
		t.Fatalf("New() error = %v, want a warning rather than a failure", err)
	}
	if b == nil {
		t.Fatal("New() returned no bot")
	}

	output := logs.String()
	if !strings.Contains(output, InviteURL("app-123")) {
		t.Errorf("startup log did not contain the invite link:\n%s", output)
	}
	if !strings.Contains(output, "not been added to any Discord server") {
		t.Errorf("startup log did not explain the problem:\n%s", output)
	}
}

func TestInviteLinkIncludesTheCommandsScope(t *testing.T) {
	// Without applications.commands the bot can post but /vs never appears,
	// which is the confusing half-working state to avoid.
	if !strings.Contains(InviteURL("app-123"), "applications.commands") {
		t.Errorf("InviteURL() = %q, want the applications.commands scope", InviteURL("app-123"))
	}
}

func TestInviteLinkIsLoggedOncePerOutage(t *testing.T) {
	fake := startFakeDiscord(t)

	var logs bytes.Buffer
	b, err := newTestBotWithLogger(t, newTestStore(t, monitored("chan-1")), log.New(&logs, "", 0))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Access is lost after startup, so the guidance comes from the poll loop.
	fake.setNoAccess(true)
	b.tick(t.Context())
	b.tick(t.Context())
	b.tick(t.Context())

	// Once, not on every failing poll: a service logging this block every 60s
	// would bury everything else.
	if got := strings.Count(logs.String(), "oauth2/authorize"); got != 1 {
		t.Errorf("invite link logged %d times, want 1", got)
	}
}
