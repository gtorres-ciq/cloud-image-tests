package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// jobLabel is independent of the opaque identity used for state and artifacts.
func jobLabel(j Job) string {
	parts := []string{j.Suite, j.BaseImage, j.Shape}
	if j.Variant != "" {
		parts = append(parts, j.Variant)
	}
	if j.Config != "" {
		parts = append(parts, "config: "+j.Config)
	}
	for i, p := range parts {
		parts[i] = markdownCell(p)
	}
	return strings.Join(parts, " / ")
}

func jobLink(j Job) string {
	label := strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]").Replace(jobLabel(j))
	return fmt.Sprintf("[%s](jobs/%s/job.log)", label, j.ID)
}

func reportDuration(seconds float64) string {
	d := time.Duration(seconds+0.5) * time.Second
	if d >= time.Hour {
		return fmt.Sprintf("%dh %dm %ds", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
	}
	if d >= time.Minute {
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func writeRunOverview(md *strings.Builder, st *RunState) {
	counts := map[JobStatus]int{}
	for _, id := range st.Order {
		counts[st.Jobs[id].Status]++
	}
	fmt.Fprintf(md, "**Jobs:** passed %d; test failures %d; infrastructure failures %d; quarantined %d", counts[StatusPassed], counts[StatusFailedReal], counts[StatusFailedInfra], counts[StatusQuarantined])
	if counts[StatusRunning]+counts[StatusQueued] > 0 {
		fmt.Fprintf(md, "; running %d; queued %d", counts[StatusRunning], counts[StatusQueued])
	}
	fmt.Fprint(md, ".\n\n")
}

func failureSummary(detail string) string {
	lines := strings.Split(strings.TrimSpace(detail), "\n")
	summary := ""
	for _, l := range lines {
		if strings.Contains(l, "packet loss") {
			summary = strings.TrimSpace(l)
			break
		}
	}
	if summary == "" {
		for i := len(lines) - 1; i >= 0; i-- {
			if s := strings.TrimSpace(lines[i]); s != "" {
				summary = s
				break
			}
		}
	}
	r := []rune(summary)
	if len(r) > 220 {
		summary = string(r[:220]) + "..."
	}
	return markdownCell(summary)
}

var quotaMetricPattern = regexp.MustCompile(`(?i)Quota ['"]([^'"]+)['"]`)

func writeGroupedInfraFailures(md *strings.Builder, st *RunState) {
	fmt.Fprint(md, "## Infra Failures\n\n")
	type group struct {
		cause    string
		stockout bool
		details  map[string]bool
		jobs     []*JobRecord
	}
	groups := map[string]*group{}
	for _, id := range st.Order {
		rec := st.Jobs[id]
		if rec.Status != StatusFailedInfra {
			continue
		}
		a := Attempt{}
		if len(rec.Attempts) > 0 {
			a = rec.Attempts[len(rec.Attempts)-1]
		}
		cause := a.Result
		if cause == "" {
			cause = "unknown infrastructure error"
		}
		family := strings.ToUpper(strings.Split(rec.Job.Shape, "-")[0])
		if cause == ClassStockout {
			// A stockout is fleet-wide by the time the job fails: the sweep
			// covered every eligible zone of the shape's zone set, and the
			// last attempt's region is just wherever the sweep happened to
			// end. Group by family; per-job lines carry the sweep evidence.
			key := cause + "/" + family
			g := groups[key]
			if g == nil {
				g = &group{cause: cause + " / " + family, stockout: true, details: map[string]bool{}}
				groups[key] = g
			}
			g.details[strings.Join(strings.Fields(a.Detail), " ")] = true
			g.jobs = append(g.jobs, rec)
			continue
		}
		region := zoneRegion(a.Zone)
		if region == "" {
			region = "unknown region"
		}
		metric := ""
		if m := quotaMetricPattern.FindStringSubmatch(a.Detail); len(m) > 1 {
			metric = m[1]
		}
		// Unknown quota/infra causes retain their distinct diagnostics instead of
		// collapsing unrelated errors. Quota aggregates by region and metric.
		key := cause + "/" + family + "/" + region + "/" + metric
		if metric == "" {
			key += "/" + a.Detail
		}
		g := groups[key]
		if g == nil {
			g = &group{cause: cause + " / " + family + " / " + region, details: map[string]bool{}}
			if metric != "" {
				g.cause += " / " + metric
			}
			groups[key] = g
		}
		g.details[strings.Join(strings.Fields(a.Detail), " ")] = true
		g.jobs = append(g.jobs, rec)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		fmt.Fprintln(md, "none")
	}
	for _, k := range keys {
		g := groups[k]
		fmt.Fprintf(md, "- **%s - %d jobs**\n", markdownCell(g.cause), len(g.jobs))
		details := make([]string, 0, len(g.details))
		for detail := range g.details {
			if detail != "" {
				details = append(details, detail)
			}
		}
		sort.Strings(details)
		for _, detail := range details {
			fmt.Fprintf(md, "  - %s\n", markdownCell(detail))
		}
		for _, rec := range g.jobs {
			fmt.Fprintf(md, "  - %s\n", jobLink(rec.Job))
			if g.stockout {
				fmt.Fprintf(md, "    %s\n", markdownCell(stockoutCoverage(rec)))
			}
		}
	}
	fmt.Fprintln(md)
}

// stockoutCoverage summarizes a stockout job's zone sweep from recorded
// attempts: completed sweeps, distinct zones tried versus configured, and the
// configured zones no sweep ever reached (excluded by placement - typically a
// regional CPU budget that cannot fit the job).
func stockoutCoverage(rec *JobRecord) string {
	distinct := map[string]bool{}
	for _, a := range rec.Attempts {
		distinct[a.Zone] = true
	}
	var untried []string
	for _, z := range rec.Job.Zones {
		if !distinct[z] {
			untried = append(untried, z)
		}
	}
	s := fmt.Sprintf("%d completed sweeps across %d of %d configured zones (%d attempts)",
		rec.StockoutRounds, len(distinct), len(rec.Job.Zones), len(rec.Attempts))
	if len(untried) > 0 {
		s += "; zones never attempted: " + strings.Join(untried, ", ")
	}
	return s
}

func writeRetryCategory(md *strings.Builder, st *RunState, testRetries bool) {
	heading := "Passed after infrastructure retries"
	if testRetries {
		heading = "Passed after test retries"
	}
	fmt.Fprintf(md, "## %s\n\n", heading)
	found := false
	for _, id := range st.Order {
		rec := st.Jobs[id]
		if rec.Status != StatusPassed || len(rec.Attempts) < 2 {
			continue
		}
		hasTestFailure := false
		counts := map[string]int{}
		for _, a := range rec.Attempts[:len(rec.Attempts)-1] {
			counts[a.Result]++
			hasTestFailure = hasTestFailure || a.Result == ClassFail
		}
		if hasTestFailure != testRetries {
			continue
		}
		found = true
		keys := make([]string, 0, len(counts))
		for k := range counts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var reasons []string
		for _, k := range keys {
			reasons = append(reasons, fmt.Sprintf("%d %s", counts[k], k))
		}
		last := rec.Attempts[len(rec.Attempts)-1]
		fmt.Fprintf(md, "- %s: %s; passed in %s (%d attempts).\n", jobLink(rec.Job), strings.Join(reasons, ", "), markdownCell(last.Zone), len(rec.Attempts))
	}
	if !found {
		fmt.Fprintln(md, "none")
	}
	fmt.Fprintln(md)
}
