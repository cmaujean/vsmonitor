// Package monitor determines the state of a single Vintage Story server.
package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultMasterServerURL is the public Vintage Story server list.
const DefaultMasterServerURL = "https://masterserver.vintagestory.at/api/v1/servers/list"

// DefaultPort is the port a Vintage Story server listens on unless configured otherwise.
const DefaultPort = 42420

// Listing is one server as published by the master server.
//
// Note maxPlayers arrives as a JSON string, not a number.
type Listing struct {
	Name        string `json:"serverName"`
	Address     string `json:"serverIP"`
	Players     int    `json:"players"`
	MaxPlayers  string `json:"maxPlayers"`
	GameVersion string `json:"gameVersion"`
	HasPassword bool   `json:"hasPassword"`
	Whitelisted bool   `json:"whitelisted"`
	Description string `json:"gameDescription"`
	Playstyle   struct {
		ID string `json:"id"`
	} `json:"playstyle"`
	Mods []struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	} `json:"mods"`
}

// MaxPlayersInt parses MaxPlayers, returning 0 when it is absent or malformed.
func (l Listing) MaxPlayersInt() int {
	n, err := strconv.Atoi(strings.TrimSpace(l.MaxPlayers))
	if err != nil {
		return 0
	}
	return n
}

type listResponse struct {
	Status string    `json:"status"`
	Data   []Listing `json:"data"`
}

// MasterServer fetches and searches the public server list.
type MasterServer struct {
	URL    string
	Client *http.Client
}

// NewMasterServer returns a MasterServer for url, falling back to the public one.
//
// serverconfig.json states MasterserverUrl as a base url with a trailing slash
// (".../api/v1/servers/"), but the list itself is served from /list. Accept
// either form so a url can be copied straight out of the server's config.
func NewMasterServer(url string, timeout time.Duration) *MasterServer {
	url = strings.TrimSpace(url)
	if url == "" {
		url = DefaultMasterServerURL
	}
	if strings.HasSuffix(url, "/") {
		url += "list"
	}
	return &MasterServer{
		URL:    url,
		Client: &http.Client{Timeout: timeout},
	}
}

// Fetch returns every server currently advertised to the master server.
func (m *MasterServer) Fetch(ctx context.Context) ([]Listing, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vsmonitor (Vintage Story server status check)")

	resp, err := m.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("master server returned %s", resp.Status)
	}

	var parsed listResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decoding master server response: %w", err)
	}
	if parsed.Status != "ok" {
		return nil, fmt.Errorf("master server reported status %q", parsed.Status)
	}
	return parsed.Data, nil
}

// Find returns the listing for host:port, or nil when the server is not advertised.
//
// The master server records whichever address the game server advertised from,
// which is normally an IP but may be a hostname, and may omit the port. Match
// against the resolved IPs of host as well as host itself so a server can be
// configured by either name or address.
func Find(listings []Listing, host string, port int, resolved []string) *Listing {
	keys := make(map[string]bool, len(resolved)+1)
	keys[key(host, port)] = true
	for _, ip := range resolved {
		keys[key(ip, port)] = true
	}

	for i := range listings {
		address := strings.ToLower(strings.TrimSpace(listings[i].Address))
		if address == "" {
			continue
		}
		if !strings.Contains(address, ":") {
			address = fmt.Sprintf("%s:%d", address, DefaultPort)
		}
		if keys[address] {
			return &listings[i]
		}
	}
	return nil
}

func key(host string, port int) string {
	return fmt.Sprintf("%s:%d", strings.ToLower(strings.TrimSpace(host)), port)
}

// ResolveIPs returns the IP addresses host resolves to. A host that is already
// an IP literal resolves to itself. Failure yields no addresses rather than an
// error, since matching can still succeed on the hostname itself.
func ResolveIPs(ctx context.Context, host string) []string {
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}
	}

	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil
	}
	return addrs
}
