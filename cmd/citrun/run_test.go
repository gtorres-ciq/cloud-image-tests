// cmd/citrun/run_test.go
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunDirFresh(t *testing.T) {
	dir := t.TempDir()
	if err := runDirFresh(dir); err != nil {
		t.Fatalf("runDirFresh: want nil for a dir with no state.json, got %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runDirFresh(dir); err == nil {
		t.Fatal("runDirFresh: want error once state.json exists, got nil")
	}
}

func TestCmdRunTierFlag(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "citrun.yaml")
	if err := os.WriteFile(configPath, []byte(tierConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	if code := cmdRun([]string{"-config", configPath, "-dry-run", "-tier", "nope"}); code != 3 {
		// 2 is reserved for the infra-only verdict (see TestFinalExitCode);
		// internal errors must not collide with it.
		t.Errorf("unknown tier: code = %d, want 3", code)
	}
	// Default and explicit "all" expand the full matrix without error.
	for _, tier := range []string{"all", ""} {
		args := []string{"-config", configPath, "-dry-run"}
		if tier != "" {
			args = append(args, "-tier", tier)
		}
		if code := cmdRun(args); code != 0 {
			t.Errorf("tier %q: code = %d, want 0", tier, code)
		}
	}
	if code := cmdRun([]string{"-config", configPath, "-dry-run", "-tier", "1"}); code != 0 {
		t.Errorf("tier 1: code = %d, want 0", code)
	}
}

// Exit-code contract for `citrun run` and `citrun rerun-failed`, consumed by
// the GCE pipeline via the status.txt marker: 0 = all jobs passed (quarantined
// jobs do not fail the run); 1 = at least one real test failure; 2 = only
// infrastructure failures, no real test failures (the pipeline reports this
// as UNSTABLE instead of FAILURE); 3 = citrun internal error (bad config,
// scheduler failure, usage). Code 2 is reserved for the infra-only verdict
// and must never be returned for an internal error.
func TestFinalExitCode(t *testing.T) {
	mk := func(status JobStatus) *RunState {
		st := NewRunState("r", time.Now(), []Job{{ID: "j"}})
		st.Jobs["j"].Status = status
		return st
	}
	both := func() *RunState {
		st := NewRunState("r", time.Now(), []Job{{ID: "infra"}, {ID: "real"}})
		st.Jobs["infra"].Status = StatusFailedInfra
		st.Jobs["real"].Status = StatusFailedReal
		return st
	}
	cases := []struct {
		name string
		st   func() *RunState
		want int
	}{
		{"all passed", func() *RunState { return mk(StatusPassed) }, 0},
		{"quarantined does not fail the run", func() *RunState { return mk(StatusQuarantined) }, 0},
		{"infra-only failures", func() *RunState { return mk(StatusFailedInfra) }, 2},
		{"real failures", func() *RunState { return mk(StatusFailedReal) }, 1},
		{"real failure outranks infra", both, 1},
		{"no jobs", func() *RunState { return NewRunState("r", time.Now(), nil) }, 0},
	}
	for _, c := range cases {
		if got := finalExitCode(c.st()); got != c.want {
			t.Errorf("%s: finalExitCode = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestFormatTotalTime(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{66*time.Minute + 33*time.Second, "66m 33s"},
		{59 * time.Minute, "59m 00s"},
		{90 * time.Second, "1m 30s"},
		{42 * time.Second, "42s"},
		{0, "0s"},
	}
	for _, c := range cases {
		if got := formatTotalTime(c.in); got != c.want {
			t.Errorf("formatTotalTime(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTierConfigYAMLNamesQuotedSoOneIsNotOctal(t *testing.T) {
	if !strings.Contains(tierConfig, `"1":`) {
		t.Fatalf("tier keys must be quoted in YAML so 1 stays a string: %s", tierConfig)
	}
}
