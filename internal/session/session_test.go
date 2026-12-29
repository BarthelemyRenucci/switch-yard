package session

import "testing"

func TestLiveColumn(t *testing.T) {
	tests := []struct {
		status Status
		want   Column
		known  bool
	}{
		{StatusBusy, ColumnRunning, true},
		{StatusWaiting, ColumnWaiting, true},
		{StatusIdle, ColumnIdle, true},
		{"", ColumnIdle, false},
		{"from-the-future", ColumnIdle, false},
	}
	for _, tt := range tests {
		got, known := Live{Status: tt.status}.Column()
		if got != tt.want || known != tt.known {
			t.Errorf("status %q: got (%v, %v), want (%v, %v)", tt.status, got, known, tt.want, tt.known)
		}
	}
}

func TestAutomated(t *testing.T) {
	tests := []struct {
		kind, entrypoint string
		want             bool
	}{
		{"interactive", "cli", false},
		{"interactive", "sdk-cli", true}, // claude -p
		{"interactive", "sdk-py", true},
		{"daemon", "cli", true},
		{"daemon-worker", "cli", true},
		{"bg", "cli", false},
		{"", "", false},
		{"new-kind", "new-entrypoint", false},
	}
	for _, tt := range tests {
		if got := (Live{Kind: tt.kind, Entrypoint: tt.entrypoint}).Automated(); got != tt.want {
			t.Errorf("kind %q, entrypoint %q: got %v", tt.kind, tt.entrypoint, got)
		}
	}
}

func TestSpareIsAutomated(t *testing.T) {
	if !(Live{Kind: "bg", Entrypoint: "cli", Job: "j", Spare: true}).Automated() {
		t.Error("a process that Claude Code keeps ready is no session of the user")
	}
}

func TestEndedColumn(t *testing.T) {
	if got := EndedColumn(false); got != ColumnDone {
		t.Errorf("not archived: got %v", got)
	}
	if got := EndedColumn(true); got != ColumnArchived {
		t.Errorf("archived: got %v", got)
	}
}
