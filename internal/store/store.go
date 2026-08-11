// Package store persists the set of monitored servers.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ErrNotFound is returned when no monitored server matches.
var ErrNotFound = errors.New("server not found")

// ErrDuplicate is returned when a server is already monitored in a channel.
var ErrDuplicate = errors.New("server is already monitored in this channel")

// Server is one monitored Vintage Story server.
//
// A server is identified by channel, host and port, so the same game server
// can be tracked in more than one channel.
type Server struct {
	GuildID   string `json:"guild_id"`
	ChannelID string `json:"channel_id"`
	Host      string `json:"host"`
	Port      int    `json:"port"`

	// DisplayName is shown when the server is not advertised and its real name
	// is therefore unknown.
	DisplayName string `json:"display_name,omitempty"`

	// MasterServerURL overrides the default master server for this entry.
	MasterServerURL string `json:"master_server_url,omitempty"`

	// MessageID is the status message being kept up to date.
	MessageID string `json:"message_id,omitempty"`

	// LastState is the most recent state, used to detect transitions.
	LastState string `json:"last_state,omitempty"`
}

// Key identifies a server within a channel.
func (s Server) Key() string {
	return fmt.Sprintf("%s/%s:%d", s.ChannelID, strings.ToLower(s.Host), s.Port)
}

// Address renders the server as host:port.
func (s Server) Address() string {
	return fmt.Sprintf("%s:%d", s.Host, s.Port)
}

// Label is the friendliest available name for the server.
func (s Server) Label() string {
	if name := strings.TrimSpace(s.DisplayName); name != "" {
		return name
	}
	return s.Address()
}

type file struct {
	Servers []Server `json:"servers"`
}

// Store is a concurrency-safe, file-backed set of monitored servers.
//
// Chat commands mutate it while the poll loop reads it, so every method takes
// the lock and writes are flushed to disk immediately.
type Store struct {
	path string

	mu      sync.RWMutex
	servers []Server
}

// Open loads the store at path, creating an empty one if it does not exist.
func Open(path string) (*Store, error) {
	s := &Store{path: path}

	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	var parsed file
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	s.servers = parsed.Servers

	return s, nil
}

// List returns a copy of every monitored server.
func (s *Store) List() []Server {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return append([]Server(nil), s.servers...)
}

// ListChannel returns the servers monitored in one channel.
func (s *Store) ListChannel(channelID string) []Server {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var found []Server
	for _, server := range s.servers {
		if server.ChannelID == channelID {
			found = append(found, server)
		}
	}
	return found
}

// Count returns how many servers are monitored.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return len(s.servers)
}

// Add stores a new server, rejecting one already monitored in that channel.
func (s *Store) Add(server Server) error {
	server.Host = strings.TrimSpace(server.Host)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.indexOf(server.Key()) >= 0 {
		return ErrDuplicate
	}
	s.servers = append(s.servers, server)

	return s.save()
}

// Remove deletes a server from a channel and returns what was removed.
func (s *Store) Remove(channelID, host string, port int) (Server, error) {
	key := Server{ChannelID: channelID, Host: host, Port: port}.Key()

	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.indexOf(key)
	if i < 0 {
		return Server{}, ErrNotFound
	}

	removed := s.servers[i]
	s.servers = append(s.servers[:i], s.servers[i+1:]...)

	return removed, s.save()
}

// Update replaces a stored server, matched on its key. Used by the poll loop
// to record message ids and state transitions.
func (s *Store) Update(server Server) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.indexOf(server.Key())
	if i < 0 {
		return ErrNotFound
	}
	s.servers[i] = server

	return s.save()
}

// indexOf must be called with the lock held.
func (s *Store) indexOf(key string) int {
	for i, server := range s.servers {
		if server.Key() == key {
			return i
		}
	}
	return -1
}

// save must be called with the write lock held.
//
// The file is written to a temporary path and renamed, so a crash mid-write
// cannot leave a truncated store behind.
func (s *Store) save() error {
	if dir := filepath.Dir(s.path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("creating store directory: %w", err)
		}
	}

	raw, err := json.MarshalIndent(file{Servers: s.servers}, "", "  ")
	if err != nil {
		return err
	}

	temp := s.path + ".tmp"
	if err := os.WriteFile(temp, raw, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", temp, err)
	}
	if err := os.Rename(temp, s.path); err != nil {
		return fmt.Errorf("replacing %s: %w", s.path, err)
	}

	return nil
}
