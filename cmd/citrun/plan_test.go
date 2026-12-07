package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type imageResolverFunc func(context.Context, string) (string, error)

func (f imageResolverFunc) Resolve(ctx context.Context, s string) (string, error) { return f(ctx, s) }
func TestV2ImageResolution(t *testing.T) {
	src := "projects/p/global/images/family/rocky"
	input := []Job{{Image: src, SourceImage: src, BaseImage: "rocky"}, {Image: src, BaseImage: "rocky"}, {Image: "projects/p/global/images/pinned"}, {Image: "projects/p/global/images/family/skipped", Quarantined: "pending"}}
	calls := 0
	resolver := imageResolverFunc(func(_ context.Context, s string) (string, error) {
		calls++
		if s != src {
			t.Fatal(s)
		}
		return "projects/p/global/images/version1", nil
	})
	got, err := ResolvePlanImages(context.Background(), input, resolver)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || got[0].Image != "projects/p/global/images/version1" || got[1].Image != got[0].Image || got[0].BaseImage != "rocky" || input[0].Image != src {
		t.Fatalf("bad resolution: %v calls%d", got, calls)
	}
	before := append([]Job(nil), input...)
	_, err = ResolvePlanImages(context.Background(), input, imageResolverFunc(func(context.Context, string) (string, error) { return "", errors.New("lookup failed") }))
	if err == nil || !reflect.DeepEqual(input, before) {
		t.Fatal("failed resolution mutated source")
	}
}
func TestV2PlanPersistence(t *testing.T) {
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := ExpandV2(c, JobFilter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	jobs[0].ManagerArgs = []string{"-lssd_skip_vm=true"}
	jobs[0].Image = "projects/p/global/images/pinned"
	st := NewRunState("id", time.Now(), jobs)
	st.Plan = &PlanMetadata{SchemaVersion: 2, RotationIndex: 0, CreatedAt: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), SourceConfig: v2Fixture}
	dir := t.TempDir()
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Plan, st.Plan) || !reflect.DeepEqual(got.Jobs[jobs[0].ID].Job, jobs[0]) {
		t.Fatal("state lost frozen execution settings")
	}
	if err := SavePlan(dir, ResolvedPlan{Metadata: *st.Plan, Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plan.json")); err != nil {
		t.Fatal(err)
	}
}
func TestV2ManagerPreflight(t *testing.T) {
	jobs := []Job{{Image: "projects/p/global/images/family/rocky", ManagerArgs: []string{"-lssd_skip_vm=true"}}}
	probes, lookups := 0, 0
	probe := func(context.Context, string) (map[string]bool, error) {
		probes++
		return map[string]bool{"lssd_skip_vm": true, "project": false, "filter": false, "images": false, "zones": false, "parallel_count": false, "out_path": false, "timeout": false, "x86_shape": false}, nil
	}
	resolver := imageResolverFunc(func(context.Context, string) (string, error) {
		lookups++
		return "projects/p/global/images/pinned", nil
	})
	got, err := PrepareV2(context.Background(), "manager", jobs, probe, resolver)
	if err != nil || got[0].Image != "projects/p/global/images/pinned" || probes != 1 || lookups != 1 {
		t.Fatalf("preflight %v %v", got, err)
	}
	jobs[0].ManagerArgs = []string{"-missing"}
	_, err = PrepareV2(context.Background(), "manager", jobs, probe, resolver)
	if err == nil || lookups != 1 {
		t.Fatal("unsupported flag reached image lookup")
	}
	jobs[0].Quarantined = "pending"
	_, err = PrepareV2(context.Background(), "manager", jobs, probe, resolver)
	if err != nil || probes != 2 || lookups != 1 {
		t.Fatal("quarantine caused external preflight")
	}
}

func TestV2ResumeFrozenPlan(t *testing.T) {
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := ExpandV2(c, JobFilter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	jobs[0].Image = "projects/p/global/images/pinned"
	jobs[0].ManagerArgs = []string{"-lssd_skip_vm=true"}
	st := NewRunState("frozen", time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), jobs)
	st.Plan = &PlanMetadata{SchemaVersion: 2, RotationIndex: 0, CreatedAt: st.Started, SourceConfig: v2Fixture}
	for _, r := range st.Jobs {
		r.Status = StatusFailedReal
	}
	before := st.Jobs[jobs[0].ID].Job
	prepareResume(&Scheduler{st: st, clock: realClock{}}, &fakeChecker{}, t.TempDir(), true)
	if !reflect.DeepEqual(st.Jobs[jobs[0].ID].Job, before) {
		t.Fatal("rerun reselected frozen job")
	}
	dir := t.TempDir()
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	if _, _, err := refreshRunConfig(dir, st, c); err != nil {
		t.Fatal(err)
	}
	got := st.Jobs[jobs[0].ID].Job
	if got.Image != before.Image || !reflect.DeepEqual(got.ManagerArgs, before.ManagerArgs) || got.Shape != before.Shape || got.RotationIndex != 0 {
		t.Fatal("refresh changed execution identity")
	}
}
func TestV2CompletedReportLinksFrozenPlan(t *testing.T) {
	st := NewRunState("id", time.Now(), []Job{{ID: "j", Config: "p", Suite: "lssd", Variant: "metal"}})
	st.Plan = &PlanMetadata{SchemaVersion: 2, RotationIndex: 0}
	md, csv := BuildReport(st, t.TempDir(), 5)
	if !strings.Contains(md, "rotation index: 0") || !strings.Contains(md, "plan.json") || !strings.Contains(csv, "variant") {
		t.Fatal("v2 report lacks plan context")
	}
}
