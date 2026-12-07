package main

import "sort"

// CPURequirements includes the total CPU quota exactly once and sums each
// explicit family reservation. Legacy jobs are interpreted by budgetKeys so
// their historical optional-family semantics remain unchanged.
func CPURequirements(job Job) map[string]int {
	if len(job.CPUReservations) == 0 {
		m := map[string]int{"CPUS": job.CPUCost}
		if job.BudgetKey != "" && job.BudgetKey != "CPUS" {
			m[job.BudgetKey] = job.CPUCost
		}
		return m
	}
	m := map[string]int{"CPUS": 0}
	for _, r := range job.CPUReservations {
		m["CPUS"] += r.CPUs
		if r.Family != "CPUS" {
			m[r.Family] += r.CPUs
		}
	}
	return m
}
func explicitBudgetKeys(job Job) []string {
	keys := []string{"CPUS"}
	for key := range CPURequirements(job) {
		if key != "CPUS" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys[1:])
	return keys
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
