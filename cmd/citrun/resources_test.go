package main

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestV2CPUReservations(t *testing.T) {
	j := Job{CPUCost: 10, CPUReservations: []CPUReservation{{Family: "C3_CPUS", CPUs: 4}, {Family: "N2_CPUS", CPUs: 2}, {Family: "C3_CPUS", CPUs: 3}, {Family: "CPUS", CPUs: 1}}}
	if got := CPURequirements(j); !reflect.DeepEqual(got, map[string]int{"CPUS": 10, "C3_CPUS": 7, "N2_CPUS": 2}) {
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
	legacy := Job{CPUCost: 10, BudgetKey: "N2_CPUS"}
	if !s.fitsConfiguredBudget(legacy, "r") {
		t.Fatal("legacy missing-family behavior changed")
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
	if s.usedCPU["r"]["CPUS"] != 10 || s.usedCPU["r"]["C3_CPUS"] != 8 || s.usedCPU["r"]["N2_CPUS"] != 2 {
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
	for _, family := range []string{"CPUS", "C3_CPUS", "N2_CPUS"} {
		if !s.quotaPenalty[family+"|r"].After(now) {
			t.Fatalf("no penalty for %s", family)
		}
	}
}
