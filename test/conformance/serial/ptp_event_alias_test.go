package test

import "testing"

func TestEventIfaceAlias(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		// Hardware lab: the daemon publishes the first port alias of the NIC.
		{"ens7f1np1", "ens7fx"},
		{"ens2f2np2", "ens2fx"},
		// Kind/netdevsim names carry no np suffix and must pass through.
		{"ens1f0", "ens1f0"},
		{"ens2f0", "ens2f0"},
		{"ens1f1", "ens1f1"},
		// Non-port identifiers used by other event values.
		{"CLOCK_REALTIME", "CLOCK_REALTIME"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := eventIfaceAlias(tt.in); got != tt.want {
			t.Errorf("eventIfaceAlias(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
