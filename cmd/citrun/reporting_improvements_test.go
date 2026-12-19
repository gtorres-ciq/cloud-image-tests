package main

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

func TestExplicitReservationDiagnosticsShowActualLimitingFamilies(t *testing.T) {
	cfg := &Config{SafetyFactor: .8, Budgets: Budgets{Regions: map[string]map[string]int{
		"us-central1": {"CPUS": 100, "C3_CPUS": 6, "N2_CPUS": 10},
		"us-east1":    {"CPUS": 100, "C3_CPUS": 100},
	}}}
	job := Job{ID: "multi", Shape: "display-shape", BudgetKey: "UNRELATED_SHAPE_CPUS", CPUCost: 10, CPUReservations: []CPUReservation{{Family: "C3_CPUS", CPUs: 8}, {Family: "N2_CPUS", CPUs: 2}}, Zones: []string{"us-east1-b", "us-central1-a"}}
	err := validatePlaceable(cfg, []Job{job})
	if err == nil {
		t.Fatal("accepted infeasible job")
	}
	text := err.Error()
	for _, want := range []string{
		"us-central1", "C3_CPUS: required=8, configured=6, usable=4 (limiting)",
		"N2_CPUS: required=2, configured=10, usable=8",
		"us-east1", "N2_CPUS: required=2, configured=missing, usable=0 (limiting)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in diagnostics:\n%s", want, text)
		}
	}
	// The job charges only its dedicated family pools — the shared CPUS
	// line must not appear in its diagnostics ("CPUS:" standalone, not as
	// the suffix of a family key like C3_CPUS).
	if strings.Contains(text, ": CPUS: required=") || strings.Contains(text, "; CPUS: required=") {
		t.Errorf("diagnostics blame the shared CPUS pool:\n%s", text)
	}
	st := NewRunState("r", time.Now(), []Job{job})
	var b strings.Builder
	renderExcludedZones(&b, cfg, st)
	text = b.String()
	for _, want := range []string{"region=us-central1", "C3_CPUS: required=8, configured=6, usable=4 (limiting)", "region=us-east1", "N2_CPUS: required=2, configured=missing, usable=0 (limiting)"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in status:\n%s", want, text)
		}
	}
	if strings.Contains(text, "UNRELATED_SHAPE_CPUS") {
		t.Fatalf("status blames an unreserved family:\n%s", text)
	}
}
func TestExcludedZonesKeepDifferentReservationProfiles(t *testing.T) {
	cfg := &Config{SafetyFactor: 1, Budgets: Budgets{Regions: map[string]map[string]int{"us-central1": {"CPUS": 100, "C3_CPUS": 4, "N2_CPUS": 1}}}}
	first := Job{ID: "c3", Shape: "same-shape", CPUCost: 8, CPUReservations: []CPUReservation{{Family: "C3_CPUS", CPUs: 8}}, Zones: []string{"us-central1-a"}}
	second := first
	second.ID = "n2"
	second.CPUCost = 2
	second.CPUReservations = []CPUReservation{{Family: "N2_CPUS", CPUs: 2}}
	third := first
	third.ID = "same-profile-another-image"
	st := NewRunState("r", time.Now(), []Job{first, second, third})
	excluded, zero := excludedZones(cfg, st)
	if len(excluded) != 2 || zero != 3 {
		t.Fatalf("profile deduplication lost diagnostics: %d profiles, %d unplaceable jobs", len(excluded), zero)
	}
	var b strings.Builder
	renderExcludedZones(&b, cfg, st)
	for _, want := range []string{"C3_CPUS: required=8, configured=4, usable=4 (limiting)", "N2_CPUS: required=2, configured=1, usable=1 (limiting)"} {
		if !strings.Contains(b.String(), want) {
			t.Fatal("missing profile", want, b.String())
		}
	}
}
func TestV2CSVImageResolutionLabels(t *testing.T) {
	family := "projects/p/global/images/family/rocky"
	pinned := "projects/p/global/images/rocky-v1"
	tests := []struct{ name, image, source, quarantine, resolved, resolution string }{
		{"quarantined-family", family, family, "pending IDPF", "", "deferred"},
		{"quarantined-older-state", family, "", "pending zones", "", "deferred"},
		{"active-pinned", pinned, family, "", pinned, "resolved"},
		{"quarantined-pinned", pinned, pinned, "pending suite", pinned, "resolved"},
		{"active-unresolved", family, family, "", "", "unresolved"},
		{"quarantined-short-reference", "/rocky-linux-9", "", "pending image", "", "deferred"},
		{"active-short-reference", "rocky-linux-9", "", "", "", "unresolved"},
		{"quarantined-invalid-url", "https://other.example/projects/p/global/images/rocky-v1", "", "pending image", "", "deferred"},
		{"quarantined-nested-url", "https://www.googleapis.com/compute/v1/https://compute.googleapis.com/compute/v1/" + pinned, "", "pending image", "", "deferred"},
		{"active-google-url", "https://www.googleapis.com/compute/v1/" + pinned, family, "", "https://www.googleapis.com/compute/v1/" + pinned, "resolved"},
		{"active-compute-url", "https://compute.googleapis.com/compute/v1/" + pinned, family, "", "https://compute.googleapis.com/compute/v1/" + pinned, "resolved"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job := Job{ID: "j", BaseImage: "rocky", Image: tc.image, SourceImage: tc.source, Quarantined: tc.quarantine}
			st := NewRunState("r", time.Now(), []Job{job})
			st.Plan = &PlanMetadata{SchemaVersion: 2}
			rows, err := csv.NewReader(strings.NewReader(buildCSV(st, t.TempDir()))).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			values := map[string]string{}
			for i, key := range rows[0] {
				values[key] = rows[1][i]
			}
			if values["resolved_image"] != tc.resolved || values["image_resolution"] != tc.resolution {
				t.Fatalf("false resolution claim: %v", values)
			}
			source := tc.source
			if source == "" {
				source = tc.image
			}
			if values["source_image"] != source {
				t.Fatalf("lost source image: %v", values)
			}
		})
	}
	// New image columns are v2-only, preserving the established v1 CSV contract.
	st := NewRunState("legacy", time.Now(), []Job{{ID: "j", Image: family}})
	rows, err := csv.NewReader(strings.NewReader(buildCSV(st, t.TempDir()))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], ",") != "config,image,shape,suite,status,attempts,wall_seconds,zones,reason" {
		t.Fatalf("v1 header changed: %v", rows[0])
	}
}
