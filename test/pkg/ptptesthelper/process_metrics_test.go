package ptptesthelper

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

const (
	processStatusType = "# TYPE openshift_ptp_process_status gauge\n"
	restartCountType  = "# TYPE openshift_ptp_process_restart_count counter\n"
	scrapeMetrics     = "# TYPE promhttp_metric_handler_requests_in_flight gauge\npromhttp_metric_handler_requests_in_flight 1\n"
)

func TestProcessSignalPattern(t *testing.T) {
	for _, tc := range []struct {
		process, comm string
		want          bool
	}{
		{"phc2sys", "phc2sys", true},
		{"phc2sys", "phc2sys.real", true},
		{"phc2sys", "phc2sys-real", false},
		{"phc2sys", "phc2sys.real2", false},
		{"ts2phc", "ts2phc", true},
		{"ts2phc", "ts2phc.real", false},
	} {
		// pkill -x requires the pattern to match the full process name.
		pattern := regexp.MustCompile("^(" + processSignalPattern(tc.process) + ")$")
		if got := pattern.MatchString(tc.comm); got != tc.want {
			t.Errorf("signal %s: match %q = %t, want %t", tc.process, tc.comm, got, tc.want)
		}
	}
}

func TestDaemonChildPIDsCmd(t *testing.T) {
	cmd := daemonChildPIDsCmd(`phc2sys(\.real)?`)
	for _, want := range []string{
		`pgrep -x 'phc2sys(\.real)?'`,
		`daemon=$(pgrep -x ptp)`,
		`awk '/^PPid:/{print $2}'`,
		`&& echo $p; done; true`,
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("daemonChildPIDsCmd() = %q, want to contain %q", cmd, want)
		}
	}
}

func parseSnapshot(t *testing.T, text string) ProcessMetricsSnapshot {
	t.Helper()
	snapshot, err := parseProcessMetrics(text)
	if err != nil {
		t.Fatalf("parseProcessMetrics(%q): %v", text, err)
	}
	return snapshot
}

func TestParseProcessMetrics(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		wantErr bool
	}{
		{
			// A counter may be created before the process status is reported.
			name: "counter-only scrape",
			text: restartCountType +
				`openshift_ptp_process_restart_count{config="ts2phc.0.config",node="node1",process="ts2phc"} 2` + "\n",
		},
		{
			name: "scrape with no process metrics",
			text: scrapeMetrics,
		},
		{
			name:    "empty scrape",
			text:    "",
			wantErr: true,
		},
		{
			name:    "malformed value",
			text:    processStatusType + `openshift_ptp_process_status{config="c",node="n",process="p"} notanumber` + "\n",
			wantErr: true,
		},
		{
			name:    "missing labels",
			text:    processStatusType + `openshift_ptp_process_status{config="c",process="p"} 1` + "\n",
			wantErr: true,
		},
		{
			name: "duplicate series",
			text: processStatusType +
				`openshift_ptp_process_status{config="c",node="n",process="p"} 1` + "\n" +
				`openshift_ptp_process_status{config="c",node="n",process="p"} 0` + "\n",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		if _, err := parseProcessMetrics(tc.text); (err != nil) != tc.wantErr {
			t.Errorf("%s: parseProcessMetrics() error = %v, wantErr %t", tc.name, err, tc.wantErr)
		}
	}
}

func TestBaselineFromSnapshot(t *testing.T) {
	text := processStatusType + restartCountType +
		`openshift_ptp_process_status{config="ptp4l.0.config",node="node1",process="ptp4l"} 1
openshift_ptp_process_status{config="ptp4l.1.config",node="node2",process="ptp4l"} 1
openshift_ptp_process_status{config="ptp4l.2.config",node="node1",process="ptp4l"} 0
openshift_ptp_process_restart_count{config="ptp4l.0.config",node="node1",process="ptp4l"} 2
openshift_ptp_process_restart_count{config="ptp4l.1.config",node="node2",process="ptp4l"} 0
openshift_ptp_process_restart_count{config="ptp4l.2.config",node="node1",process="ptp4l"} 7
`
	// Only live UP tuples are selected, sorted, keeping a valid 0 counter
	// distinct from a missing one; the DOWN tuple's count is not taken.
	want := []ProcessRestartState{
		{key: processMetricKey{node: "node1", config: "ptp4l.0.config", process: "ptp4l"}, Restarts: 2},
		{key: processMetricKey{node: "node2", config: "ptp4l.1.config", process: "ptp4l"}, Restarts: 0},
	}
	baseline, err := baselineFromSnapshot([]string{"ptp4l"}, parseSnapshot(t, text))
	if err != nil {
		t.Fatalf("baselineFromSnapshot(): %v", err)
	}
	if !reflect.DeepEqual(baseline, want) {
		t.Fatalf("baselineFromSnapshot() = %v, want %v", baseline, want)
	}

	liveNoCounter := processStatusType +
		`openshift_ptp_process_status{config="ptp4l.0.config",node="node1",process="ptp4l"} 1` + "\n"
	if _, err := baselineFromSnapshot([]string{"ptp4l"}, parseSnapshot(t, liveNoCounter)); err == nil {
		t.Fatal("a live tuple without a restart count must be an error, not a zero baseline")
	}
}

func TestCheckProcessesUp(t *testing.T) {
	baseline := []ProcessRestartState{
		{key: processMetricKey{node: "node1", config: "ptp4l.0.config", process: "ptp4l"}, Restarts: 2},
		{key: processMetricKey{node: "node1", config: "ptp4l.1.config", process: "ptp4l"}, Restarts: 0},
	}
	tests := []struct {
		name    string
		text    string
		wantErr bool
	}{
		{
			name: "all baseline tuples UP",
			text: processStatusType +
				`openshift_ptp_process_status{config="ptp4l.0.config",node="node1",process="ptp4l"} 1` + "\n" +
				`openshift_ptp_process_status{config="ptp4l.1.config",node="node1",process="ptp4l"} 1` + "\n",
		},
		{
			name: "one baseline tuple DOWN",
			text: processStatusType +
				`openshift_ptp_process_status{config="ptp4l.0.config",node="node1",process="ptp4l"} 0` + "\n" +
				`openshift_ptp_process_status{config="ptp4l.1.config",node="node1",process="ptp4l"} 1` + "\n",
			wantErr: true,
		},
		{
			name: "counter presence alone",
			text: restartCountType +
				`openshift_ptp_process_restart_count{config="ptp4l.0.config",node="node1",process="ptp4l"} 3` + "\n" +
				`openshift_ptp_process_restart_count{config="ptp4l.1.config",node="node1",process="ptp4l"} 1` + "\n",
			wantErr: true,
		},
		{
			// Stale series differing in node, config or process must not
			// satisfy the baseline tuples.
			name: "only stale other tuples",
			text: processStatusType +
				`openshift_ptp_process_status{config="ptp4l.0.config",node="node2",process="ptp4l"} 1` + "\n" +
				`openshift_ptp_process_status{config="ptp4l.9.config",node="node1",process="ptp4l"} 1` + "\n" +
				`openshift_ptp_process_status{config="ptp4l.1.config",node="node1",process="ts2phc"} 1` + "\n",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		if err := CheckProcessesUp(baseline, parseSnapshot(t, tc.text)); (err != nil) != tc.wantErr {
			t.Errorf("%s: CheckProcessesUp() error = %v, wantErr %t", tc.name, err, tc.wantErr)
		}
	}
}

func TestCheckProcessRestartCounts(t *testing.T) {
	baseline := []ProcessRestartState{
		{key: processMetricKey{node: "node1", config: "ptp4l.0.config", process: "ptp4l"}, Restarts: 2},
		{key: processMetricKey{node: "node1", config: "ptp4l.1.config", process: "ptp4l"}, Restarts: 0},
	}
	counts := func(first, second string) string {
		return restartCountType +
			`openshift_ptp_process_restart_count{config="ptp4l.0.config",node="node1",process="ptp4l"} ` + first + "\n" +
			`openshift_ptp_process_restart_count{config="ptp4l.1.config",node="node1",process="ptp4l"} ` + second + "\n"
	}
	tests := []struct {
		name    string
		text    string
		delta   float64
		wantErr bool
	}{
		{name: "exact +1 on every tuple", text: counts("3", "1"), delta: 1},
		{name: "exact +0 on every tuple", text: counts("2", "0"), delta: 0},
		{name: "counter changed from baseline", text: counts("3", "0"), delta: 0, wantErr: true},
		{name: "one count beyond the delta", text: counts("4", "1"), delta: 1, wantErr: true},
		{name: "one count short of the delta", text: counts("3", "0"), delta: 1, wantErr: true},
		{
			name:    "one counter missing",
			text:    restartCountType + `openshift_ptp_process_restart_count{config="ptp4l.0.config",node="node1",process="ptp4l"} 3` + "\n",
			delta:   1,
			wantErr: true,
		},
	}
	for _, tc := range tests {
		if err := CheckProcessRestartCounts(baseline, parseSnapshot(t, tc.text), tc.delta); (err != nil) != tc.wantErr {
			t.Errorf("%s: CheckProcessRestartCounts() error = %v, wantErr %t", tc.name, err, tc.wantErr)
		}
	}

	for i := range baseline {
		baseline[i].Restarts = 0
	}
	for _, tc := range []struct {
		name, text string
		wantErr    bool
	}{
		{name: "all counters reset", text: counts("0", "0")},
		{name: "old count retained", text: counts("2", "0"), wantErr: true},
		{name: "counter absent", text: restartCountType +
			`openshift_ptp_process_restart_count{config="ptp4l.1.config",node="node1",process="ptp4l"} 0` + "\n", wantErr: true},
	} {
		if err := CheckProcessRestartCounts(baseline, parseSnapshot(t, tc.text), 0); (err != nil) != tc.wantErr {
			t.Errorf("%s: CheckProcessRestartCounts() error = %v, wantErr %t", tc.name, err, tc.wantErr)
		}
	}
}

func TestCheckProcessMetricsAbsent(t *testing.T) {
	down := processStatusType +
		`openshift_ptp_process_status{config="ts2phc.0.config",node="node1",process="ts2phc"} 0` + "\n"
	up := processStatusType +
		`openshift_ptp_process_status{config="ts2phc.0.config",node="node1",process="ts2phc"} 1` + "\n"
	retained := restartCountType +
		`openshift_ptp_process_restart_count{config="ts2phc.0.config",node="node1",process="ts2phc"} 2` + "\n"
	zero := restartCountType +
		`openshift_ptp_process_restart_count{config="ts2phc.0.config",node="node1",process="ts2phc"} 0` + "\n"
	otherProcess := processStatusType + restartCountType +
		`openshift_ptp_process_status{config="ptp4l.0.config",node="node1",process="ptp4l"} 1` + "\n" +
		`openshift_ptp_process_restart_count{config="ptp4l.0.config",node="node1",process="ptp4l"} 2` + "\n"
	otherConfig := processStatusType +
		`openshift_ptp_process_status{config="ts2phc.1.config",node="node1",process="ts2phc"} 0` + "\n"
	otherConfigCounter := restartCountType +
		`openshift_ptp_process_restart_count{config="ts2phc.1.config",node="node1",process="ts2phc"} 0` + "\n"
	tests := []struct {
		name    string
		text    string
		wantErr bool
	}{
		{name: "all process metrics removed", text: scrapeMetrics},
		{name: "unrelated process remains", text: otherProcess},
		{name: "status still DOWN", text: down, wantErr: true},
		{name: "status still UP", text: up, wantErr: true},
		{name: "counter still present", text: retained, wantErr: true},
		{name: "zero counter still present", text: zero, wantErr: true},
		{name: "status from another config remains", text: otherConfig, wantErr: true},
		{name: "counter from another config remains", text: otherConfigCounter, wantErr: true},
	}
	for _, tc := range tests {
		snapshot := parseSnapshot(t, tc.text)
		err := CheckProcessMetricsAbsent("ts2phc", snapshot)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: teardown checks error = %v, wantErr %t", tc.name, err, tc.wantErr)
		}
	}
}
