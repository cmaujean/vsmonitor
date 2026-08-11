package monitor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNewMasterServerURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty falls back to public", "", DefaultMasterServerURL},
		{"explicit list url is left alone", "https://ms.example.com/api/v1/servers/list", "https://ms.example.com/api/v1/servers/list"},
		// serverconfig.json states MasterserverUrl with a trailing slash; the
		// list lives on /list. Pasting the config value must just work.
		{"base url gains /list", "https://ms.example.com/api/v1/servers/", "https://ms.example.com/api/v1/servers/list"},
		{"whitespace is trimmed", "  https://ms.example.com/api/v1/servers/list  ", "https://ms.example.com/api/v1/servers/list"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewMasterServer(tt.in, time.Second).URL; got != tt.want {
				t.Errorf("NewMasterServer(%q).URL = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestMaxPlayersInt(t *testing.T) {
	// The master server sends maxPlayers as a string.
	tests := []struct {
		in   string
		want int
	}{
		{"16", 16},
		{" 8 ", 8},
		{"", 0},
		{"many", 0},
	}

	for _, tt := range tests {
		if got := (Listing{MaxPlayers: tt.in}).MaxPlayersInt(); got != tt.want {
			t.Errorf("MaxPlayersInt(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestFind(t *testing.T) {
	listings := []Listing{
		{Name: "by ip", Address: "198.51.100.10:27504"},
		{Name: "by hostname", Address: "vs.example.com:42420"},
		{Name: "no port", Address: "bare.example.com"},
		{Name: "uppercase", Address: "MIXED.example.com:1234"},
	}

	tests := []struct {
		name     string
		host     string
		port     int
		resolved []string
		want     string
	}{
		{"matches a literal ip", "198.51.100.10", 27504, []string{"198.51.100.10"}, "by ip"},
		{"matches via dns resolution", "vs.example.net", 27504, []string{"198.51.100.10"}, "by ip"},
		{"matches the hostname when dns fails", "vs.example.com", 42420, nil, "by hostname"},
		{"assumes the default port when absent", "bare.example.com", DefaultPort, nil, "no port"},
		{"is case insensitive", "mixed.example.com", 1234, nil, "uppercase"},
		{"wrong port does not match", "198.51.100.10", 27505, []string{"198.51.100.10"}, ""},
		{"unknown host does not match", "nope.example.com", 42420, nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Find(listings, tt.host, tt.port, tt.resolved)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("Find() = %q, want no match", got.Name)
				}
				return
			}
			if got == nil {
				t.Fatalf("Find() = no match, want %q", tt.want)
			}
			if got.Name != tt.want {
				t.Errorf("Find() = %q, want %q", got.Name, tt.want)
			}
		})
	}
}

func TestFetch(t *testing.T) {
	body := `{"status":"ok","data":[
		{"serverName":"Test","serverIP":"198.51.100.10:27504","players":3,"maxPlayers":"8",
		 "gameVersion":"1.22.6","hasPassword":true,"whitelisted":false,
		 "playstyle":{"id":"surviveandbuild"},"mods":[{"id":"a","version":"1"}]}]}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	listings, err := NewMasterServer(server.URL, time.Second).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(listings) != 1 {
		t.Fatalf("Fetch() returned %d listings, want 1", len(listings))
	}

	got := listings[0]
	if got.Name != "Test" || got.Players != 3 || got.MaxPlayersInt() != 8 {
		t.Errorf("unexpected listing: %+v", got)
	}
	if !got.HasPassword || got.Whitelisted {
		t.Errorf("flags decoded wrong: password=%t whitelist=%t", got.HasPassword, got.Whitelisted)
	}
	if len(got.Mods) != 1 {
		t.Errorf("got %d mods, want 1", len(got.Mods))
	}
}

func TestFetchRejectsBadResponses(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		// Requesting the base url instead of /list returns 200 with no body,
		// which must be an error rather than "no servers listed".
		{"empty body", http.StatusOK, "", "decoding"},
		{"error status", http.StatusInternalServerError, "{}", "500"},
		{"status not ok", http.StatusOK, `{"status":"error","data":[]}`, "reported status"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			_, err := NewMasterServer(server.URL, time.Second).Fetch(context.Background())
			if err == nil {
				t.Fatalf("Fetch() succeeded, want an error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Fetch() error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestProbe(t *testing.T) {
	// A listening socket is reachable...
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	host, port := splitHostPort(t, server.URL)

	prober := Prober{Timeout: 2 * time.Second}
	if reachable, _ := prober.Probe(context.Background(), host, port); !reachable {
		t.Error("Probe() on a listening port = false, want true")
	}

	// ...and once closed, it is not.
	server.Close()
	if reachable, _ := prober.Probe(context.Background(), host, port); reachable {
		t.Error("Probe() on a closed port = true, want false")
	}
}

// splitHostPort pulls the host and port out of an httptest server URL.
func splitHostPort(t *testing.T, rawURL string) (string, int) {
	t.Helper()

	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parsing %q: %v", rawURL, err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatalf("parsing port of %q: %v", rawURL, err)
	}
	return parsed.Hostname(), port
}
