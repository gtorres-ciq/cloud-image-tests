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
		summary = string(r[:220]) + "…"
	}
	return markdownCell(summary)
}

var quotaMetricPattern = regexp.MustCompile(`(?i)Quota ['"]([^'"]+)['"]`)

func writeGroupedInfraFailures(md *strings.Builder, st *RunState) {
	fmt.Fprint(md, "## Infra Failures\n\n")
	type group struct {
		cause   string
		details map[string]bool
		jobs    []Job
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
		region := zoneRegion(a.Zone)
		if region == "" {
			region = "unknown region"
		}
		family := strings.ToUpper(strings.Split(rec.Job.Shape, "-")[0])
		metric := ""
		if m := quotaMetricPattern.FindStringSubmatch(a.Detail); len(m) > 1 {
			metric = m[1]
		}
		// Unknown quota/infra causes retain their distinct diagnostics instead of
		// collapsing unrelated errors. Stockouts aggregate across zones in a region.
		key := cause + "/" + family + "/" + region + "/" + metric
		if metric == "" && cause != ClassStockout {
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
		g.jobs = append(g.jobs, rec.Job)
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
		fmt.Fprintf(md, "- **%s — %d jobs**\n", markdownCell(g.cause), len(g.jobs))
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
		for _, j := range g.jobs {
			fmt.Fprintf(md, "  - %s\n", jobLink(j))
		}
	}
	fmt.Fprintln(md)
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
