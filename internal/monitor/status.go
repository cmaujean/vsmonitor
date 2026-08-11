package monitor

import (
	"context"
	"net"
	"strconv"
	"time"
)

// State is the health of a Vintage Story server, derived from two independent
// signals: whether the master server advertises it, and whether its game port
// accepts a TCP connection.
//
// Keeping both signals is the whole point of this tool. The master server list
// alone cannot tell "the server is off" apart from "the server is running but
// stopped advertising", and those need different fixes.
type State string

const (
	// StateUp is advertised and reachable: healthy.
	StateUp State = "up"

	// StateNotAdvertising is reachable but absent from the master server.
	// Players who know the address can connect, but nobody can find it in the
	// public list. Usually AdvertiseServer is off, ServerName is unset, or the
	// heartbeat to the master server is failing.
	StateNotAdvertising State = "not_advertising"

	// StateStaleListing is advertised but not reachable. The master server has
	// not yet expired an entry for a server that has stopped, so this is the
	// normal first minute or two of an outage.
	StateStaleListing State = "stale_listing"

	// StateDown is neither advertised nor reachable: the server is off.
	StateDown State = "down"

	// StateUnknown means the master server could not be reached, so the
	// advertised signal is missing and no conclusion can be drawn.
	StateUnknown State = "unknown"
)

// Status is one observation of the monitored server.
type Status struct {
	State     State
	Listed    bool
	Reachable bool
	Latency   time.Duration
	Listing   *Listing // nil unless Listed
	Err       error    // master server fetch failure, if any
	CheckedAt time.Time
}

// Description renders the state as a short human-readable sentence.
func (s Status) Description() string {
	switch s.State {
	case StateUp:
		return "Online"
	case StateNotAdvertising:
		return "Online, but not listed on the master server"
	case StateStaleListing:
		return "Listed, but not accepting connections"
	case StateDown:
		return "Offline"
	default:
		return "Unknown — could not reach the master server"
	}
}

// Healthy reports whether players can actually connect.
func (s Status) Healthy() bool {
	return s.State == StateUp || s.State == StateNotAdvertising
}

// Classify derives a State from the two signals. masterErr non-nil means the
// advertised signal is unavailable: report reachability alone rather than
// claiming the server is down, since a master server outage is not an outage
// of the game server.
func Classify(listed, reachable bool, masterErr error) State {
	if masterErr != nil {
		if reachable {
			return StateNotAdvertising
		}
		return StateUnknown
	}

	switch {
	case listed && reachable:
		return StateUp
	case listed && !reachable:
		return StateStaleListing
	case !listed && reachable:
		return StateNotAdvertising
	default:
		return StateDown
	}
}

// Prober reports whether a TCP port accepts connections.
type Prober struct {
	Timeout time.Duration
}

// Probe dials host:port and reports whether the connection was accepted, plus
// how long it took. A refused or timed-out connection is a negative result,
// not an error.
func (p Prober) Probe(ctx context.Context, host string, port int) (bool, time.Duration) {
	dialer := net.Dialer{Timeout: p.Timeout}
	address := net.JoinHostPort(host, strconv.Itoa(port))

	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", address)
	elapsed := time.Since(start)
	if err != nil {
		return false, elapsed
	}
	conn.Close()

	return true, elapsed
}

// Snapshot is one fetch of the master server list.
//
// The list covers every advertised server, so a single fetch answers the
// advertised signal for every server being monitored. Fetching it once per
// cycle rather than once per server keeps a megabyte of JSON off the wire.
type Snapshot struct {
	Listings []Listing
	Err      error
	TakenAt  time.Time
}

// Take fetches the master server list, capturing any failure rather than
// returning it, so one bad fetch degrades every server's result identically.
func (m *MasterServer) Take(ctx context.Context) Snapshot {
	listings, err := m.Fetch(ctx)
	return Snapshot{Listings: listings, Err: err, TakenAt: time.Now()}
}

// Checker evaluates servers against a snapshot.
type Checker struct {
	Prober Prober
}

// Check probes host:port and combines the result with the snapshot.
func (c Checker) Check(ctx context.Context, snapshot Snapshot, host string, port int) Status {
	status := Status{CheckedAt: time.Now(), Err: snapshot.Err}

	status.Reachable, status.Latency = c.Prober.Probe(ctx, host, port)

	if snapshot.Err == nil {
		resolved := ResolveIPs(ctx, host)
		if listing := Find(snapshot.Listings, host, port, resolved); listing != nil {
			status.Listed = true
			status.Listing = listing
		}
	}

	status.State = Classify(status.Listed, status.Reachable, status.Err)

	return status
}

// Monitor checks one Vintage Story server, for the single-shot -check path.
type Monitor struct {
	Host   string
	Port   int
	Master *MasterServer
	Prober Prober
}

// Check performs both signals and classifies the result.
func (m *Monitor) Check(ctx context.Context) Status {
	// Both signals are independent, so overlap them: a slow master server
	// should not delay the reachability answer.
	snapshots := make(chan Snapshot, 1)
	go func() { snapshots <- m.Master.Take(ctx) }()

	checker := Checker{Prober: m.Prober}

	// Probe first so it runs while the fetch is in flight, then combine.
	reachable, latency := checker.Prober.Probe(ctx, m.Host, m.Port)
	snapshot := <-snapshots

	status := Status{CheckedAt: time.Now(), Err: snapshot.Err, Reachable: reachable, Latency: latency}
	if snapshot.Err == nil {
		resolved := ResolveIPs(ctx, m.Host)
		if listing := Find(snapshot.Listings, m.Host, m.Port, resolved); listing != nil {
			status.Listed = true
			status.Listing = listing
		}
	}
	status.State = Classify(status.Listed, status.Reachable, status.Err)

	return status
}
