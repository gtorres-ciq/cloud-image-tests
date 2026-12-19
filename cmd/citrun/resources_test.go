package main

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestV2CPUReservations(t *testing.T) {
	j := Job{CPUCost: 10, CPUReservations: []CPUReservation{{Family: "C3_CPUS", CPUs: 4}, {Family: "N2_CPUS", CPUs: 2}, {Family: "C3_CPUS", CPUs: 3}, {Family: "CPUS", CPUs: 1}}}
	// One pool per family: C3/N2 reservations charge their own metrics, only
	// the shared-pool (CPUS) reservation charges region-wide CPUS.
	if got := CPURequirements(j); !reflect.DeepEqual(got, map[string]int{"CPUS": 1, "C3_CPUS": 7, "N2_CPUS": 2}) {
		t.Fatalf("requirements: %v", got)
	}
	cfg := &Config{SafetyFactor: 1, Budgets: Budgets{Regions: map[string]map[string]int{"r": {"CPUS": 100, "C3_CPUS": 7, "N2_CPUS": 2}}}}
	st := NewRunState("r", time.Now(), nil)
	s := NewScheduler(cfg, st, nil, realClock{}, t.TempDir())
	if !s.fitsConfiguredBudget(j, "r") {
		t.Fatal("valid multi-family job rejected")
	}
	delete(cfg.Budgets.Regions["r"], "N2_CPUS")
	if s.fitsConfiguredBudget(j, "r") {
		t.Fatal("missing family silently ignored")
	}
	// A dedicated-family job never falls back to region CPUS: GCP would
	// reject the instance with a family quota error in a region without
	// that family's quota.
	legacy := Job{CPUCost: 10, BudgetKey: "N2_CPUS"}
	if s.fitsConfiguredBudget(legacy, "r") {
		t.Fatal("family job placed in region lacking its family budget")
	}
	// With the family budget present and large enough, the job places on the
	// family key alone — region CPUS is not consulted for dedicated families.
	cfg.Budgets.Regions["r"]["N2_CPUS"] = 2
	if !s.fitsConfiguredBudget(Job{CPUCost: 2, BudgetKey: "N2_CPUS"}, "r") {
		t.Fatal("family job rejected in region defining its family budget")
	}
}

// TestDedicatedFamilyIgnoresRegionCPUS reproduces the us-east5 case from
// kernel-test run 63: a C3 job was excluded from a region whose C3_CPUS
// budget fit the job but whose region-wide CPUS budget did not. GCP charges
// C3 instances against C3_CPUS only (verified live 2026-12-19), so the region
// must be feasible and swept.
func TestDedicatedFamilyIgnoresRegionCPUS(t *testing.T) {
	cfg := &Config{SafetyFactor: 1, Budgets: Budgets{Regions: map[string]map[string]int{
		"us-east5": {"CPUS": 750, "C3_CPUS": 1568}, // CPUS < 1152 < C3_CPUS
	}}}
	st := NewRunState("r", time.Now(), nil)
	s := NewScheduler(cfg, st, nil, realClock{}, t.TempDir())
	metal := Job{ID: "metal", Shape: "c3-standard-192-metal", CPUCost: 1152, BudgetKey: "C3_CPUS",
		Zones: []string{"us-east5-a", "us-east5-b"}, Timeout: Duration(30 * time.Minute)}
	if !s.fitsConfiguredBudget(metal, "us-east5") {
		t.Fatal("C3 job excluded by region CPUS: GCP charges C3_CPUS only")
	}
	if z := s.pickZone(metal, ""); z != "us-east5-a" && z != "us-east5-b" {
		t.Fatalf("pickZone = %q, want a us-east5 zone", z)
	}
	s.charge(metal, "us-east5", 1)
	if s.usedCPU["us-east5"]["CPUS"] != 0 || s.usedCPU["us-east5"]["C3_CPUS"] != 1152 {
		t.Fatalf("charge: %v", s.usedCPU)
	}
}

func TestV2CPUAdmission(t *testing.T) {
	cfg := &Config{SafetyFactor: 1, Budgets: Budgets{Regions: map[string]map[string]int{"r": {"CPUS": 100, "C3_CPUS": 8, "N2_CPUS": 4}}}}
	s := NewScheduler(cfg, NewRunState("r", time.Now(), nil), nil, realClock{}, t.TempDir())
	j := Job{Shape: "shape", CPUCost: 10, CPUReservations: []CPUReservation{{Family: "C3_CPUS", CPUs: 8}, {Family: "N2_CPUS", CPUs: 2}}}
	if s.headroom(j, "r") < j.CPUCost {
		t.Fatal("job does not fit")
	}
	s.charge(j, "r", 1)
	// Dedicated families charge only their own metric — never the
	// region-wide CPUS pool.
	if s.usedCPU["r"]["CPUS"] != 0 || s.usedCPU["r"]["C3_CPUS"] != 8 || s.usedCPU["r"]["N2_CPUS"] != 2 {
		t.Fatalf("wrong atomic charge: %v", s.usedCPU)
	}
	if s.headroom(j, "r") >= j.CPUCost {
		t.Fatal("over-admitted exhausted family")
	}
	s.charge(j, "r", -1)
	for _, n := range s.usedCPU["r"] {
		if n != 0 {
			t.Fatal("leaked reservation")
		}
	}
}
func TestV2PlacementDiagnostics(t *testing.T) {
	cfg := &Config{SafetyFactor: 1, Budgets: Budgets{Regions: map[string]map[string]int{"us-central1": {"CPUS": 300, "C4_CPUS": 300}}}}
	j := Job{ID: "metal", Shape: "c4-metal", CPUCost: 288, BudgetKey: "C4_CPUS", Zones: []string{"us-central1-a"}}
	if err := validatePlaceable(cfg, []Job{j}); err != nil {
		t.Fatal(err)
	}
	cfg.SafetyFactor = .9
	if err := validatePlaceable(cfg, []Job{j}); err == nil {
		t.Fatal("288 CPUs fit in 270")
	}
	j.Quarantined = "pending image and zones"
	if err := validatePlaceable(cfg, []Job{j}); err != nil {
		t.Fatal(err)
	}
	cfg.SafetyFactor = 1
	j.Quarantined = ""
	j.CPUCost = 8
	j.CPUReservations = []CPUReservation{{Family: "C3_CPUS", CPUs: 8}}
	if err := validatePlaceable(cfg, []Job{j}); err == nil {
		t.Fatal("missing explicit family considered placeable")
	}
}

func TestV2CPUQuotaCooldownUsesReservations(t *testing.T) {
	cfg := &Config{SafetyFactor: 1, Retries: Retries{Quota: 3, CooldownBase: Duration(time.Second)}, Budgets: Budgets{Regions: map[string]map[string]int{"r": {"CPUS": 100, "C3_CPUS": 40, "N2_CPUS": 20}}}}
	job := Job{ID: "j", CPUCost: 10, BudgetKey: "CPUS", Shape: "s", Zones: []string{"r-a"}, CPUReservations: []CPUReservation{{Family: "C3_CPUS", CPUs: 8}, {Family: "N2_CPUS", CPUs: 2}}}
	now := time.Now()
	st := NewRunState("r", now, []Job{job})
	s := NewScheduler(cfg, st, nil, realClock{}, t.TempDir())
	s.jobCtx = context.Background()
	s.charge(job, "r", 1)
	st.Jobs["j"].Attempts = []Attempt{{Start: now, Zone: "r-a", Result: "running"}}
	s.handleCompletion(completion{jobID: "j", zone: "r-a", start: now, end: now, res: Result{Classification: ClassQuota}})
	// Penalties land on exactly the pools the job charges — the dedicated
	// family metrics, not the shared CPUS pool.
	for _, family := range []string{"C3_CPUS", "N2_CPUS"} {
		if !s.quotaPenalty[family+"|r"].After(now) {
			t.Fatalf("no penalty for %s", family)
		}
	}
	if s.quotaPenalty["CPUS|r"].After(now) {
		t.Fatal("penalty leaked to the shared CPUS pool")
	}
}
