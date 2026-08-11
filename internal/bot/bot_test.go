package bot

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bwmarrin/discordgo"

	"vsmonitor/internal/config"
	"vsmonitor/internal/store"
)

// call is one request the bot made to Discord.
type call struct {
	Method string
	Path   string
	Body   string
}

// fakeDiscord stands in for the Discord REST API so the update mechanism can
// be tested without a guild, a token, or the network.
type fakeDiscord struct {
	mu    sync.Mutex
	calls []call

	// messageGone makes an edit fail the way Discord does when the message has
	// been deleted out from under the bot.
	messageGone bool

	// noAccess makes channel calls fail the way Discord does when the bot is
	// not in the server.
	noAccess bool

	// guilds is what /users/@me/guilds reports.
	guilds string

	nextID int
}

func (f *fakeDiscord) setMessageGone(gone bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messageGone = gone
}

func (f *fakeDiscord) setNoAccess(denied bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noAccess = denied
	if denied {
		f.guilds = `[]`
	}
}

func (f *fakeDiscord) snapshot() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeDiscord) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		f.mu.Lock()
		f.calls = append(f.calls, call{Method: r.Method, Path: r.URL.Path, Body: string(body)})
		denied, gone, guilds := f.noAccess, f.messageGone, f.guilds
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasSuffix(r.URL.Path, "/users/@me/guilds"):
			if guilds == "" {
				guilds = `[{"id":"g1","name":"Test"}]`
			}
			_, _ = w.Write([]byte(guilds))

		case strings.HasSuffix(r.URL.Path, "/users/@me"):
			_, _ = w.Write([]byte(`{"id":"app-123","username":"vsmonitor","bot":true}`))

		// 50001 is Missing Access: authenticated, but not in the server.
		case denied && strings.Contains(r.URL.Path, "/channels/"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":50001,"message":"Missing Access"}`))

		case r.Method == http.MethodPatch:
			if gone {
				w.WriteHeader(http.StatusNotFound)
				// 10008 is Unknown Message.
				_, _ = w.Write([]byte(`{"code":10008,"message":"Unknown Message"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"msg-1"}`))

		case r.Method == http.MethodPost:
			f.mu.Lock()
			f.nextID++
			id := f.nextID
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"msg-` + strconv.Itoa(id) + `"}`))

		default:
			_, _ = w.Write([]byte(`{"id":"chan-1","name":"general","type":0}`))
		}
	})
}

// posts counts message posts, optionally only those carrying content (alerts).
func (f *fakeDiscord) posts(alertsOnly bool) int {
	var n int
	for _, c := range f.snapshot() {
		if c.Method != http.MethodPost || !strings.HasSuffix(c.Path, "/messages") {
			continue
		}
		if alertsOnly && !strings.Contains(c.Body, `"content"`) {
			continue
		}
		if !alertsOnly && strings.Contains(c.Body, `"content":"`) && !strings.Contains(c.Body, `"embed`) {
			continue
		}
		n++
	}
	return n
}

func (f *fakeDiscord) patches() int {
	var n int
	for _, c := range f.snapshot() {
		if c.Method == http.MethodPatch && strings.Contains(c.Path, "/messages") {
			n++
		}
	}
	return n
}

// startFakeDiscord points discordgo at a stub server for the duration of a test.
func startFakeDiscord(t *testing.T) *fakeDiscord {
	t.Helper()

	fake := &fakeDiscord{}
	server := httptest.NewServer(fake.handler())
	t.Cleanup(server.Close)

	channels, users := discordgo.EndpointChannels, discordgo.EndpointUsers
	discordgo.EndpointChannels = server.URL + "/channels/"
	discordgo.EndpointUsers = server.URL + "/users/"
	t.Cleanup(func() {
		discordgo.EndpointChannels = channels
		discordgo.EndpointUsers = users
	})

	return fake
}

// startEmptyMasterServer serves a valid but empty server list, so the
// advertised signal is a definite "no" rather than an error.
func startEmptyMasterServer(t *testing.T) string {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","data":[]}`))
	}))
	t.Cleanup(server.Close)

	return server.URL
}

// newTestStore returns a store backed by a temp file, holding the given servers.
func newTestStore(t *testing.T, servers ...store.Server) *store.Store {
	t.Helper()

	s, err := store.Open(filepath.Join(t.TempDir(), "servers.json"))
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	for _, server := range servers {
		if err := s.Add(server); err != nil {
			t.Fatalf("store.Add() error = %v", err)
		}
	}
	return s
}

// monitored is a server that never answers, so every check is a definite down.
func monitored(channel string) store.Server {
	return store.Server{
		GuildID:   "g1",
		ChannelID: channel,
		Host:      "127.0.0.1",
		Port:      1, // reserved: connections are refused immediately
	}
}

func newTestBot(t *testing.T, servers *store.Store) *Bot {
	t.Helper()

	b, err := newTestBotWithLogger(t, servers, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return b
}

func newTestBotWithLogger(t *testing.T, servers *store.Store, logger *log.Logger) (*Bot, error) {
	t.Helper()

	cfg := config.Config{
		DiscordToken:         "test-token",
		MasterServerURL:      startEmptyMasterServer(t),
		ProbeTimeoutSeconds:  2,
		MasterTimeoutSeconds: 5,
		AlertOnChange:        true,
	}

	b, err := New(cfg, servers, logger)
	if b != nil {
		t.Cleanup(func() { b.Close() })
	}
	return b, err
}

func TestFirstTickPostsThenSubsequentTicksEdit(t *testing.T) {
	fake := startFakeDiscord(t)
	b := newTestBot(t, newTestStore(t, monitored("chan-1")))

	ctx := context.Background()
	b.tick(ctx)
	b.tick(ctx)
	b.tick(ctx)

	// One message, then edited in place: the whole point of storing message ids.
	if got := fake.posts(false); got != 1 {
		t.Errorf("posted %d status messages, want exactly 1", got)
	}
	if got := fake.patches(); got != 2 {
		t.Errorf("edited %d times, want 2", got)
	}
}

func TestEachServerGetsItsOwnMessage(t *testing.T) {
	fake := startFakeDiscord(t)

	first := monitored("chan-1")
	second := monitored("chan-1")
	second.Port = 2
	third := monitored("chan-2")

	b := newTestBot(t, newTestStore(t, first, second, third))
	b.tick(context.Background())

	if got := fake.posts(false); got != 3 {
		t.Errorf("posted %d status messages, want 1 per monitored server (3)", got)
	}
}

func TestOneMasterServerFetchPerTick(t *testing.T) {
	startFakeDiscord(t)

	var fetches int
	var mu sync.Mutex
	master := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fetches++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","data":[]}`))
	}))
	defer master.Close()

	servers := newTestStore(t)
	for i := 1; i <= 4; i++ {
		server := monitored("chan-1")
		server.Port = i
		if err := servers.Add(server); err != nil {
			t.Fatalf("Add() error = %v", err)
		}
	}

	cfg := config.Config{
		DiscordToken:         "test-token",
		MasterServerURL:      master.URL,
		ProbeTimeoutSeconds:  2,
		MasterTimeoutSeconds: 5,
	}
	b, err := New(cfg, servers, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer b.Close()

	b.tick(context.Background())

	// The list covers every server, so fetching it per server would move a
	// megabyte of JSON four times over.
	mu.Lock()
	defer mu.Unlock()
	if fetches != 1 {
		t.Errorf("fetched the master server list %d times for 4 servers, want 1", fetches)
	}
}

func TestStatePersistsAcrossRestarts(t *testing.T) {
	fake := startFakeDiscord(t)
	servers := newTestStore(t, monitored("chan-1"))

	first := newTestBot(t, servers)
	first.tick(context.Background())

	// A new Bot over the same store must adopt the existing message rather
	// than posting a second one.
	second := newTestBot(t, servers)
	second.tick(context.Background())

	if got := fake.posts(false); got != 1 {
		t.Errorf("posted %d status messages across a restart, want 1", got)
	}

	saved := servers.List()[0]
	if saved.MessageID == "" {
		t.Error("store did not record a message id")
	}
	if saved.LastState != "down" {
		t.Errorf("store recorded state %q, want \"down\"", saved.LastState)
	}
}

func TestRepostsWhenTheMessageWasDeleted(t *testing.T) {
	fake := startFakeDiscord(t)
	b := newTestBot(t, newTestStore(t, monitored("chan-1")))

	b.tick(context.Background())

	// Somebody deletes the status message; the next edit 404s.
	fake.setMessageGone(true)
	b.tick(context.Background())

	if got := fake.posts(false); got != 2 {
		t.Errorf("posted %d messages, want 2 (the original plus a replacement)", got)
	}
}

func TestNoAlertOnTheFirstObservation(t *testing.T) {
	fake := startFakeDiscord(t)
	b := newTestBot(t, newTestStore(t, monitored("chan-1")))

	b.tick(context.Background())

	// The first tick establishes a baseline. Alerting here would mean every
	// restart announces a state change that never happened.
	if got := fake.posts(true); got != 0 {
		t.Errorf("posted %d alerts on the first observation, want 0", got)
	}
}

func TestAlertsOnStateChange(t *testing.T) {
	fake := startFakeDiscord(t)

	// Pretend the previous run saw the server up.
	server := monitored("chan-1")
	server.MessageID = "msg-1"
	server.LastState = "up"

	b := newTestBot(t, newTestStore(t, server))
	b.tick(context.Background())

	var alerts []string
	for _, c := range fake.snapshot() {
		if c.Method == http.MethodPost && strings.Contains(c.Body, `"content"`) {
			alerts = append(alerts, c.Body)
		}
	}
	if len(alerts) != 1 {
		t.Fatalf("posted %d alerts, want 1 for up -> down", len(alerts))
	}
	if !strings.Contains(alerts[0], "Offline") || !strings.Contains(alerts[0], "was: Online") {
		t.Errorf("alert body = %s, want it to describe the transition", alerts[0])
	}
}

func TestTickWithNoServersDoesNothing(t *testing.T) {
	fake := startFakeDiscord(t)
	b := newTestBot(t, newTestStore(t))

	b.tick(context.Background())

	for _, c := range fake.snapshot() {
		if strings.Contains(c.Path, "/messages") {
			t.Errorf("contacted Discord with nothing to monitor: %s %s", c.Method, c.Path)
		}
	}
}
