package monitor

import (
	"errors"
	"testing"
)

func TestClassify(t *testing.T) {
	boom := errors.New("master server unreachable")

	tests := []struct {
		name      string
		listed    bool
		reachable bool
		err       error
		want      State
	}{
		{"advertised and reachable", true, true, nil, StateUp},
		{"advertised but port dead", true, false, nil, StateStaleListing},
		{"reachable but unadvertised", false, true, nil, StateNotAdvertising},
		{"neither", false, false, nil, StateDown},

		// A master server outage must not be reported as a game server outage.
		{"master down, port open", false, true, boom, StateNotAdvertising},
		{"master down, port dead", false, false, boom, StateUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.listed, tt.reachable, tt.err); got != tt.want {
				t.Errorf("Classify(%t, %t, %v) = %q, want %q",
					tt.listed, tt.reachable, tt.err, got, tt.want)
			}
		})
	}
}

func TestHealthy(t *testing.T) {
	tests := []struct {
		state State
		want  bool
	}{
		{StateUp, true},
		// Players can still connect if they know the address.
		{StateNotAdvertising, true},
		{StateStaleListing, false},
		{StateDown, false},
		{StateUnknown, false},
	}

	for _, tt := range tests {
		if got := (Status{State: tt.state}).Healthy(); got != tt.want {
			t.Errorf("%q.Healthy() = %t, want %t", tt.state, got, tt.want)
		}
	}
}
