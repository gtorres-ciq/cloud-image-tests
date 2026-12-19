package main

import "sort"

// CPURequirements maps each VM family the job reserves to the single GCP
// quota pool that family draws from. GCP charges exactly one pool per VM:
// dedicated-pool families (C3_CPUS, N2_CPUS, ...) never touch the region-wide
// CPUS quota, and shared-pool families (N1/E2/G2, budget key "CPUS") charge
// only CPUS. Verified live 2026-12-19 in ciq-test-servers: a c3-standard-4
// raised C3_CPUS usage only (CPUS stayed 0); an e2-standard-4 raised CPUS
// only (E2_CPUS stayed 0).
func CPURequirements(job Job) map[string]int {
	if len(job.CPUReservations) == 0 {
		if job.BudgetKey != "" && job.BudgetKey != "CPUS" {
			return map[string]int{job.BudgetKey: job.CPUCost}
		}
		return map[string]int{"CPUS": job.CPUCost}
	}
	m := map[string]int{}
	for _, r := range job.CPUReservations {
		if r.Family != "" && r.Family != "CPUS" {
			m[r.Family] += r.CPUs
		} else {
			m["CPUS"] += r.CPUs
		}
	}
	return m
}
func explicitBudgetKeys(job Job) []string {
	reqs := CPURequirements(job)
	keys := make([]string, 0, len(reqs))
	if _, ok := reqs["CPUS"]; ok {
		keys = append(keys, "CPUS")
	}
	fams := make([]string, 0, len(reqs))
	for key := range reqs {
		if key != "CPUS" {
			fams = append(fams, key)
		}
	}
	sort.Strings(fams)
	return append(keys, fams...)
}
func cpuNeed(job Job, key string) int {
	if len(job.CPUReservations) == 0 {
		return job.CPUCost
	}
	return CPURequirements(job)[key]
}

// Scaled capacity is only a ranking/diagnostic value. Feasibility tests compare
// each actual quota requirement directly, without proportional rounding.
func scaledCapacity(job Job, key string, free int) int {
	if len(job.CPUReservations) == 0 {
		return free
	}
	need := cpuNeed(job, key)
	if free < need {
		return 0
	}
	ratio := float64(free) / float64(need) * float64(job.CPUCost)
	max := int(^uint(0) >> 1)
	if ratio >= float64(max) {
		return max
	}
	return int(ratio)
}
