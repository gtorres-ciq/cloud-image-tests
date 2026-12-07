package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestV1ArchivedYAMLCompatibility(t *testing.T) {
	for _, s := range []string{strings.ReplaceAll(tierConfig, `"1":`, `1:`), strings.Replace(rulesConfig, "project: p", "<<: &defaults {project: p}", 1)} {
		if _, err := loadYAML(t, s); err != nil {
			t.Fatal(err)
		}
	}
}
func TestV2RejectsInvalidSafetyAndQuarantine(t *testing.T) {
	for _, factor := range []string{"-1", ".nan", "0", "1.01"} {
		if _, err := loadYAML(t, "safety_factor: "+factor+"\n"+v2Fixture); err == nil {
			t.Fatalf("accepted factor %s", factor)
		}
	}
	for _, s := range []string{strings.Replace(v2Fixture, "groups: [scsi]", "groups: [scsi], quarantine: ''", 1), v2Fixture + "quarantine: [{shape: n1-standard-4}]\n"} {
		if _, err := loadYAML(t, s); err == nil {
			t.Fatal("accepted quarantine without reason")
		}
	}
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	c.V2.Matrix[0].Quarantine = "keep quarantined"
	c.Quarantine = []QuarantineEntry{{Shape: "n1-*"}}
	jobs, err := ExpandV2(c, JobFilter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Quarantined == "" {
		t.Fatal("empty global quarantine activated policy")
	}
}
func TestV2ProtectsManagerSemanticAliases(t *testing.T) {
	for _, flag := range []string{"machine_type", "test_projects", "zone_override", "all_image_families", "exclude", "exclude_discrete_tests", "print", "validate", "compute_endpoint_override", "architecture_type", "set_exit_status", "gcs_path", "local_path", "write_local_artifacts", "accelerator_count", "network", "subnet"} {
		if err := ValidateManagerArgs([]string{"--" + flag + "=value"}, map[string]bool{flag: false}); err == nil {
			t.Fatal("accepted runner semantic override", flag)
		}
	}
}
func TestV2PreflightRequiresGeneratedFlags(t *testing.T) {
	jobs := []Job{{Arch: "arm64", Image: "projects/p/global/images/pinned"}}
	probe := func(context.Context, string) (map[string]bool, error) {
		return map[string]bool{"project": false, "filter": false}, nil
	}
	if _, err := PrepareV2(context.Background(), "manager", jobs, probe, imageResolverFunc(func(context.Context, string) (string, error) {
		t.Fatal("lookup before flag validation")
		return "", nil
	})); err == nil {
		t.Fatal("accepted manager without required generated options")
	}
}
func TestV2EffectiveTierIdentity(t *testing.T) {
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	p := c.V2.Matrix[0]
	p.Selection = "all"
	p.Groups = nil
	p.Shapes = []string{"n1-standard-4"}
	p.EachZone = true
	p.ZoneSet = "a"
	c.V2.Matrix = []Policy{p}
	p.Name = "other"
	p.ZoneSet = "b"
	c.V2.Matrix = append(c.V2.Matrix, p)
	c.ZoneSets["a"] = []string{"us-central1-a"}
	c.ZoneSets["b"] = []string{"us-central1-b"}
	c.Tiers = map[string][]TierEntry{"1": {{Shape: "n1-standard-4", Zones: []string{"us-central1-c"}}}}
	if _, err := ExpandV2(c, JobFilter{Tier: "1", Configs: []string{"software"}}, 0); err == nil {
		t.Fatal("accepted duplicate effective tier jobs hidden by filter")
	}
}
func TestV2RefreshPreservesTierAndScope(t *testing.T) {
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	c.Tiers = map[string][]TierEntry{"2": {{Shape: "n1-standard-4", Zones: []string{"us-central1-b"}}, {Shape: "n2-standard-4", Zones: []string{"us-central1-b"}}}}
	jobs, err := ExpandV2(c, JobFilter{Tier: "2"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	st := NewRunState("r", time.Now(), jobs)
	var meta PlanMetadata
	if err := json.Unmarshal([]byte(`{"SchemaVersion":2,"RotationIndex":0,"Filters":{"Tier":"2"},"Partial":true,"FullJobCount":2,"SelectedJobCount":2}`), &meta); err != nil {
		t.Fatal(err)
	}
	st.Plan = &meta
	dir := t.TempDir()
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	if _, _, err := refreshRunConfig(dir, st, c); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Jobs[jobs[0].ID].Job.Zones, []string{"us-central1-b"}) {
		t.Fatal("refresh lost frozen tier")
	}
	md, _ := BuildReport(st, dir, 5)
	if !strings.Contains(md, "Partial coverage") {
		t.Fatal("report hid partial coverage")
	}
}
func TestV2ReportsAllSkippedEvidence(t *testing.T) {
	job := Job{ID: "j", BaseImage: "image", Suite: "ssh", SchemaVersion: 2}
	st := NewRunState("r", time.Now(), []Job{job})
	st.Plan = &PlanMetadata{SchemaVersion: 2}
	st.Jobs["j"].Status = StatusPassed
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "jobs", "j"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "jobs", "j", "junit.xml"), []byte(`<testsuites><testsuite><testcase name="one"><skipped/></testcase></testsuite></testsuites>`), 0600); err != nil {
		t.Fatal(err)
	}
	md, csv := BuildReport(st, dir, 5)
	if !strings.Contains(md, "All-skipped") || !strings.Contains(csv, "executed_tests") {
		t.Fatal("all-skipped job looked like executed coverage")
	}
}
func TestV2ConfigSnapshotIsFrozen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(v2Fixture), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("project: changed"), 0600); err != nil {
		t.Fatal(err)
	}
	field := reflect.ValueOf(c).Elem().FieldByName("SourceYAML")
	if !field.IsValid() || string(field.Bytes()) != v2Fixture {
		t.Fatal("loaded config lacks the original frozen YAML snapshot")
	}
}
func TestV2ResumeIncludesOrphanCandidates(t *testing.T) {
	st := NewRunState("r", time.Now(), []Job{{ID: "running"}, {ID: "queued"}, {ID: "infra"}, {ID: "real"}, {ID: "passed"}})
	for id, status := range map[string]JobStatus{"running": StatusRunning, "queued": StatusQueued, "infra": StatusFailedInfra, "real": StatusFailedReal, "passed": StatusPassed} {
		st.Jobs[id].Status = status
	}
	if len(pendingV2Jobs(st, false)) != 3 || len(pendingV2Jobs(st, true)) != 4 {
		t.Fatal("potentially requeued running jobs escaped preflight")
	}
}
func TestV2LiveEmptySelectionDoesNotCreateRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(v2Fixture), 0600); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(t.TempDir(), "no-jobs")
	if code := cmdRun([]string{"-config", path, "-images", "nonexistent", "-rotation-index", "0", "-run-dir", runDir}); code != 0 {
		t.Fatal(code)
	}
	if _, err := os.Stat(runDir); !os.IsNotExist(err) {
		t.Fatal("empty selection created a misleading successful run")
	}
}
