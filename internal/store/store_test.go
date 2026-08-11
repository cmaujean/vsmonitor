package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "servers.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	return s, path
}

func server(channel, host string, port int) Server {
	return Server{GuildID: "g1", ChannelID: channel, Host: host, Port: port}
}

func TestOpenMissingFileIsEmpty(t *testing.T) {
	s, _ := newStore(t)

	if got := s.Count(); got != 0 {
		t.Errorf("Count() = %d, want 0 for a store that does not exist yet", got)
	}
}

func TestAddAndList(t *testing.T) {
	s, _ := newStore(t)

	if err := s.Add(server("c1", "vs.example.com", 42420)); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if err := s.Add(server("c1", "other.example.com", 27504)); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	if got := s.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2", got)
	}
	if got := len(s.ListChannel("c1")); got != 2 {
		t.Errorf("ListChannel(c1) returned %d, want 2", got)
	}
	if got := len(s.ListChannel("c2")); got != 0 {
		t.Errorf("ListChannel(c2) returned %d, want 0", got)
	}
}

func TestAddRejectsDuplicates(t *testing.T) {
	s, _ := newStore(t)

	if err := s.Add(server("c1", "vs.example.com", 42420)); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	err := s.Add(server("c1", "VS.example.com", 42420))
	if !errors.Is(err, ErrDuplicate) {
		t.Errorf("Add() of a duplicate = %v, want ErrDuplicate", err)
	}
}

func TestSameServerInDifferentChannels(t *testing.T) {
	s, _ := newStore(t)

	if err := s.Add(server("c1", "vs.example.com", 42420)); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	// The same game server may legitimately be tracked in two channels.
	if err := s.Add(server("c2", "vs.example.com", 42420)); err != nil {
		t.Errorf("Add() to a second channel error = %v, want success", err)
	}
	if got := s.Count(); got != 2 {
		t.Errorf("Count() = %d, want 2", got)
	}
}

func TestRemove(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Add(server("c1", "vs.example.com", 42420)); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	removed, err := s.Remove("c1", "vs.example.com", 42420)
	if err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if removed.Host != "vs.example.com" {
		t.Errorf("Remove() returned %q, want the removed server", removed.Host)
	}
	if got := s.Count(); got != 0 {
		t.Errorf("Count() = %d, want 0", got)
	}

	if _, err := s.Remove("c1", "vs.example.com", 42420); !errors.Is(err, ErrNotFound) {
		t.Errorf("Remove() of a missing server = %v, want ErrNotFound", err)
	}
}

func TestRemoveIsScopedToTheChannel(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Add(server("c1", "vs.example.com", 42420)); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	// Removing from a different channel must not touch it.
	if _, err := s.Remove("c2", "vs.example.com", 42420); !errors.Is(err, ErrNotFound) {
		t.Errorf("Remove() from another channel = %v, want ErrNotFound", err)
	}
	if got := s.Count(); got != 1 {
		t.Errorf("Count() = %d, want the server left in place", got)
	}
}

func TestUpdatePersistsMessageAndState(t *testing.T) {
	s, path := newStore(t)
	entry := server("c1", "vs.example.com", 42420)
	if err := s.Add(entry); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	entry.MessageID = "msg-1"
	entry.LastState = "up"
	if err := s.Update(entry); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	// Reopening must see the update: this is what stops a restart from
	// posting a second status message.
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	got := reopened.List()
	if len(got) != 1 {
		t.Fatalf("List() returned %d servers, want 1", len(got))
	}
	if got[0].MessageID != "msg-1" || got[0].LastState != "up" {
		t.Errorf("reloaded server = %+v, want the message id and state preserved", got[0])
	}
}

func TestUpdateUnknownServer(t *testing.T) {
	s, _ := newStore(t)

	if err := s.Update(server("c1", "vs.example.com", 42420)); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update() of an unknown server = %v, want ErrNotFound", err)
	}
}

func TestListReturnsACopy(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Add(server("c1", "vs.example.com", 42420)); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	// Mutating the result must not corrupt the store, since the poll loop
	// hands these values around while commands are mutating it.
	list := s.List()
	list[0].Host = "tampered"

	if s.List()[0].Host != "vs.example.com" {
		t.Error("List() exposed the underlying slice; callers can corrupt the store")
	}
}

func TestLabelAndAddress(t *testing.T) {
	entry := server("c1", "vs.example.com", 42420)

	if got := entry.Address(); got != "vs.example.com:42420" {
		t.Errorf("Address() = %q", got)
	}
	if got := entry.Label(); got != "vs.example.com:42420" {
		t.Errorf("Label() without a display name = %q, want the address", got)
	}

	entry.DisplayName = "Client Server"
	if got := entry.Label(); got != "Client Server" {
		t.Errorf("Label() = %q, want the display name", got)
	}
}
