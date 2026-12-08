// cmd/citrun/report.go
package main

import (
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// statusOrder is the fixed rendering order for per-config status counts:
// successes first, then real/infra failures, quarantine, then in-flight
// states. It is a deliberate reading-order choice (not the map's own keys),
// so per-config lines read "passed N, failed_real N, ..." instead of an
// alphabetical shuffle. The outer map (config name -> counts) is still
// sorted by key before rendering, per the determinism requirement.
var statusOrder = []JobStatus{
	StatusPassed, StatusFailedReal, StatusFailedInfra, StatusQuarantined, StatusRunning, StatusQueued,
}

// junitDoc is the minimal shape needed to pull failing testcases and their
// first failure detail out of a JUnit XML report.
type junitDoc struct {
	Suites []struct {
		Cases []struct {
			Name    string `xml:"name,attr"`
			Failure *struct {
				Message string `xml:"message,attr"`
				Data    string `xml:",cdata"`
			} `xml:"failure"`
		} `xml:"testcase"`
	} `xml:"testsuite"`
}

// junitFailedTests reads runDir/jobs/<jobID>/junit.xml and returns the names
// of every failing testcase in document order plus a detail string from the
// first failure (its CDATA body, falling back to the message attribute).
// Returns nil names when the file is missing, unparseable, or has no failure.
func junitFailedTests(runDir, jobID string) (names []string, detail string) {
	raw, err := os.ReadFile(filepath.Join(runDir, "jobs", jobID, "junit.xml"))
	if err != nil {
		return nil, ""
	}
	var doc junitDoc
	if xml.Unmarshal(raw, &doc) != nil {
		return nil, ""
	}
	for _, s := range doc.Suites {
		for _, c := range s.Cases {
			if c.Failure == nil {
				continue
			}
			names = append(names, c.Name)
			if detail == "" {
				detail = strings.TrimSpace(c.Failure.Data)
				if detail == "" {
					detail = c.Failure.Message
				}
			}
		}
	}
	return names, detail
}

// attemptWallSum sums WallSeconds across attempts. Attach-resolved attempts
// (End/WallSeconds zero, only Result/Detail set) simply contribute 0.
func attemptWallSum(attempts []Attempt) float64 {
	var sum float64
	for _, a := range attempts {
		sum += a.WallSeconds
	}
	return sum
}

func attemptZones(attempts []Attempt) []string {
	zones := make([]string, len(attempts))
	for i, a := range attempts {
		zones[i] = a.Zone
	}
	return zones
}

// BuildReport renders the markdown report (also used as the console output)
// and the CSV export for a run. It walks st.Order exclusively so output is
// deterministic; any intermediate map aggregation (per-config counts,
// stockouts by region/shape) sorts its keys before rendering.
func BuildReport(st *RunState, runDir string, topN int) (string, string) {
	var md strings.Builder
	fmt.Fprintf(&md, "# citrun report: %s\n\n", st.RunID)
	if st.Plan != nil && st.Plan.SchemaVersion == 2 {
		fmt.Fprintf(&md, "Schema v2; rotation index: %d. [Frozen execution plan](plan.json) records image versions, arguments and reservations.\n\n", st.Plan.RotationIndex)
		if st.Plan.Partial {
			fmt.Fprintf(&md, "Partial coverage: %d of %d planned jobs selected; %d omitted by filters/tier. Filters: %+v\n\n", st.Plan.SelectedJobCount, st.Plan.FullJobCount, st.Plan.FullJobCount-st.Plan.SelectedJobCount, st.Plan.Filters)
		}

	}
	writeRunOverview(&md, st)
	writeNVIDIAOverview(&md, st, runDir)
	writeRealFailures(&md, st, runDir)
	writeInfraFailures(&md, st)
	writePerConfigSummary(&md, st)
	if st.Plan != nil && st.Plan.SchemaVersion == 2 {
		writeV2ExecutionEvidence(&md, st, runDir)
	}
	writeSlowestPassed(&md, st, topN)
	writeFlakes(&md, st)
	writeStockouts(&md, st)
	return md.String(), buildCSV(st, runDir)
}

func writePerConfigSummary(md *strings.Builder, st *RunState) {
	counts := map[string]map[JobStatus]int{}
	for _, id := range st.Order {
		rec := st.Jobs[id]
		cfg := rec.Job.Config
		if counts[cfg] == nil {
			counts[cfg] = map[JobStatus]int{}
		}
		counts[cfg][rec.Status]++
	}
	configs := make([]string, 0, len(counts))
	for cfg := range counts {
		configs = append(configs, cfg)
	}
	sort.Strings(configs)

	fmt.Fprintf(md, "## Per-Config Summary\n\n")
	for _, cfg := range configs {
		var parts []string
		for _, s := range statusOrder {
			if n := counts[cfg][s]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", s, n))
			}
		}
		fmt.Fprintf(md, "- %s: %s\n", cfg, strings.Join(parts, ", "))
	}
	fmt.Fprintln(md)
}

func writeRealFailures(md *strings.Builder, st *RunState, runDir string) {
	fmt.Fprintf(md, "## Real Failures\n\n")
	found := false
	for _, id := range st.Order {
		rec := st.Jobs[id]
		if rec.Status != StatusFailedReal {
			continue
		}
		found = true
		names, detail := junitFailedTests(runDir, id)
		if detail == "" {
			detail = "(no junit failure message found)"
		}
		fmt.Fprintf(md, "- %s: **%s** — %s ([JUnit](jobs/%s/junit.xml))\n", jobLink(rec.Job), markdownCell(strings.Join(names, ", ")), failureSummary(detail), id)
		switch {
		case len(names) > 1:
			fmt.Fprintf(md, "    (%d failed tests)\n", len(names))
		case len(names) == 1:
			// Single failing testcase is explicitly named above.
		default:
			fmt.Fprintln(md, "    (no junit failure details)")
		}
	}
	if !found {
		fmt.Fprintln(md, "none")
	}
	fmt.Fprintln(md)
}

func writeInfraFailures(md *strings.Builder, st *RunState) {
	writeGroupedInfraFailures(md, st)
}

func writeSlowestPassed(md *strings.Builder, st *RunState, topN int) {
	type slowJob struct {
		id  string
		sum float64
	}
	var jobs []slowJob
	for _, id := range st.Order {
		rec := st.Jobs[id]
		if rec.Status != StatusPassed {
			continue
		}
		jobs = append(jobs, slowJob{id, attemptWallSum(rec.Attempts)})
	}
	// SliceStable on a slice built in Order sequence: ties keep their
	// original Order position, so the ranking is deterministic even when
	// wall-clock sums collide (e.g. multiple zero-WallSeconds jobs).
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].sum > jobs[j].sum })
	if topN >= 0 && len(jobs) > topN {
		jobs = jobs[:topN]
	}

	fmt.Fprintf(md, "## Slowest %d Passed Jobs\n\n", len(jobs))
	fmt.Fprint(md, "Ranked by total attempt wall time. Final attempt includes provisioning and test execution; retry overhead excludes scheduler backoff.\n\n")
	if len(jobs) == 0 {
		fmt.Fprintln(md, "none")
	}
	for _, j := range jobs {
		rec := st.Jobs[j.id]
		final := 0.0
		if len(rec.Attempts) > 0 {
			final = rec.Attempts[len(rec.Attempts)-1].WallSeconds
		}
		fmt.Fprintf(md, "- %s: **%s total**; %s final attempt; %s retry overhead.\n", jobLink(rec.Job), reportDuration(j.sum), reportDuration(final), reportDuration(j.sum-final))
	}
	fmt.Fprintln(md)
}

func writeFlakes(md *strings.Builder, st *RunState) {
	writeRetryCategory(md, st, false)
	writeRetryCategory(md, st, true)
}

func writeStockouts(md *strings.Builder, st *RunState) {
	fmt.Fprint(md, "Stockout counts below are allocation attempts, not distinct jobs.\n\n")
	byRegion := map[string]int{}
	byShape := map[string]int{}
	byShapeRegion := map[string]int{}
	for _, id := range st.Order {
		rec := st.Jobs[id]
		for _, a := range rec.Attempts {
			if a.Result == ClassStockout {
				region := zoneRegion(a.Zone)
				byRegion[region]++
				byShape[rec.Job.Shape]++
				byShapeRegion[rec.Job.Shape+"/"+region]++
			}
		}
	}
	writeCountSection(md, "## Stockouts by Region", byRegion)
	writeCountSection(md, "## Stockouts by Shape", byShape)
	writeCountSection(md, "## Stockouts by Shape/Region", byShapeRegion)
}

// writeCountSection renders a stockout-count section as "- <key>: <count>"
// lines in sorted-key order, with a "none" fallback when empty.
func writeCountSection(md *strings.Builder, header string, counts map[string]int) {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	fmt.Fprintf(md, "%s\n\n", header)
	if len(keys) == 0 {
		fmt.Fprintln(md, "none")
	}
	for _, k := range keys {
		fmt.Fprintf(md, "- %s: %d\n", k, counts[k])
	}
	fmt.Fprintln(md)
}

// buildCSV renders one row per job in st.Order. encoding/csv handles
// quoting so a comma or quote inside a human-written quarantine reason or a
// regex-extracted attempt detail can't corrupt the column count. runDir is
// needed to read junit failure details for failed_real rows.
func buildCSV(st *RunState, runDir string) string {
	var sb strings.Builder
	w := csv.NewWriter(&sb)
	header := []string{"config", "image", "shape", "suite", "status", "attempts", "wall_seconds", "zones", "reason"}
	v2 := st.Plan != nil && st.Plan.SchemaVersion == 2
	if v2 {
		header = append(header, "rotation_index", "variant", "group", "resolved_image", "manager_args", "cpu_requirements", "executed_tests", "skipped_tests", "execution_evidence", "source_image", "image_resolution")
	}
	w.Write(header)
	for _, id := range st.Order {
		rec := st.Jobs[id]
		wall := int(math.Round(attemptWallSum(rec.Attempts)))
		zones := strings.Join(attemptZones(rec.Attempts), " ")
		var reason string
		switch rec.Status {
		case StatusQuarantined:
			reason = rec.Job.Quarantined
		case StatusFailedReal:
			// Prefer junit data: "<first failing test>: <detail>" reads better
			// in a spreadsheet than the classifier's raw detail alone.
			if names, detail := junitFailedTests(runDir, id); len(names) > 0 {
				reason = names[0]
				if detail != "" {
					reason += ": " + detail
				}
				break
			}
			if n := len(rec.Attempts); n > 0 {
				reason = rec.Attempts[n-1].Detail
			}
		case StatusFailedInfra:
			if n := len(rec.Attempts); n > 0 {
				reason = rec.Attempts[n-1].Detail
			}
		}
		row := []string{rec.Job.Config, rec.Job.BaseImage, rec.Job.Shape, rec.Job.Suite, string(rec.Status), strconv.Itoa(len(rec.Attempts)), strconv.Itoa(wall), zones, reason}
		if v2 {
			args, _ := json.Marshal(rec.Job.ManagerArgs)
			cpus, _ := json.Marshal(CPURequirements(rec.Job))
			sourceImage := rec.Job.SourceImage
			if sourceImage == "" {
				sourceImage = rec.Job.Image
			}
			resolvedImage := rec.Job.Image
			resolution := "resolved"
			if !isConcreteReportImage(resolvedImage) {
				resolvedImage = ""
				resolution = "unresolved"
				if rec.Status == StatusQuarantined || rec.Job.Quarantined != "" {
					resolution = "deferred"
				}
			}
			row = append(row, strconv.FormatInt(st.Plan.RotationIndex, 10), rec.Job.Variant, rec.Job.Group, resolvedImage, string(args), string(cpus))
			evidence := v2JUnitEvidence(runDir, id)
			label := "unknown"
			if evidence.Known {
				label = "executed"
				if evidence.Executed == 0 && evidence.Skipped > 0 {
					label = "all-skipped"
				}
			}
			row = append(row, strconv.Itoa(evidence.Executed), strconv.Itoa(evidence.Skipped), label, sourceImage, resolution)

		}
		w.Write(row)
	}
	w.Flush()
	return sb.String()
}

// isConcreteReportImage recognizes concrete image resource references without
// looking up images or claiming that their existence has been verified.
func isConcreteReportImage(image string) bool {
	path := image
	for _, prefix := range []string{"https://www.googleapis.com/compute/v1/", "https://compute.googleapis.com/compute/v1/"} {
		if strings.HasPrefix(path, prefix) {
			path = strings.TrimPrefix(path, prefix)
			break
		}
	}
	if strings.ContainsAny(path, "?# \t\r\n") {
		return false
	}
	parts := strings.Split(path, "/")
	return len(parts) == 5 && parts[0] == "projects" && parts[1] != "" && parts[2] == "global" && parts[3] == "images" && parts[4] != ""
}

// writeReportFiles renders the report and writes report.md and report.csv
// into runDir.
func writeReportFiles(runDir string, st *RunState, topN int) error {
	md, csvOut := BuildReport(st, runDir, topN)
	if err := os.WriteFile(filepath.Join(runDir, "report.md"), []byte(md), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(runDir, "report.csv"), []byte(csvOut), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(runDir, "nvidia-kmod-summary.md"), []byte(buildNVIDIASummary(st, runDir)), 0o644)
}

// cmdReport implements `citrun report [-top N] <run-dir>`: it loads state,
// prints the markdown report to stdout, and writes report.md/report.csv.
func cmdReport(args []string) int {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	topN := fs.Int("top", 15, "number of slowest passed jobs to list")
	fs.Parse(args)
	if fs.NArg() != 1 {
		log.Print("usage: citrun report [-top N] <run-dir>")
		return 2
	}
	dir := fs.Arg(0)
	st, err := LoadState(dir)
	if err != nil {
		log.Print(err)
		return 2
	}
	md, _ := BuildReport(st, dir, *topN)
	fmt.Println(md)
	if err := writeReportFiles(dir, st, *topN); err != nil {
		log.Print(err)
		return 2
	}
	return 0
}

// Job pass/fail retains retry compatibility; JUnit evidence separately describes
// whether the tests actually executed or were skipped by their suite setup.
type executionEvidence struct {
	Executed, Skipped int
	Known             bool
}

func v2JUnitEvidence(runDir, id string) executionEvidence {
	raw, err := os.ReadFile(filepath.Join(runDir, "jobs", id, "junit.xml"))
	if err != nil {
		return executionEvidence{}
	}
	type testCase struct {
		Skipped *struct{} `xml:"skipped"`
	}
	var doc struct {
		Cases  []testCase `xml:"testcase"`
		Suites []struct {
			Cases []testCase `xml:"testcase"`
		} `xml:"testsuite"`
	}
	if xml.Unmarshal(raw, &doc) != nil {
		return executionEvidence{}
	}
	cases := doc.Cases
	for _, suite := range doc.Suites {
		cases = append(cases, suite.Cases...)
	}
	e := executionEvidence{Known: len(cases) > 0}
	for _, tc := range cases {
		if tc.Skipped != nil {
			e.Skipped++
		} else {
			e.Executed++
		}
	}
	return e
}
func writeV2ExecutionEvidence(md *strings.Builder, st *RunState, runDir string) {
	executed, skipped, unknown := 0, 0, 0
	var allSkipped, blocked, quarantined []Job
	for _, id := range st.Order {
		rec := st.Jobs[id]
		if rec.Status == StatusQuarantined {
			quarantined = append(quarantined, rec.Job)
			continue
		}
		e := v2JUnitEvidence(runDir, id)
		executed += e.Executed
		skipped += e.Skipped
		if !e.Known {
			unknown++
		}
		if rec.Status == StatusFailedInfra && e.Executed == 0 {
			blocked = append(blocked, rec.Job)
			continue
		}
		if e.Known && e.Executed == 0 && e.Skipped > 0 {
			allSkipped = append(allSkipped, rec.Job)
		}
	}
	fmt.Fprintf(md, "## Execution evidence\n\nJUnit test cases: %d executed, %d skipped; %d non-quarantined jobs have unavailable evidence. Job status alone does not establish executed coverage.\n\n", executed, skipped, unknown)
	for _, section := range []struct {
		name string
		jobs []Job
	}{
		{"Infrastructure-blocked jobs", blocked}, {"All-skipped jobs", allSkipped}, {"Quarantined jobs", quarantined},
	} {
		fmt.Fprintf(md, "### %s (%d)\n\n", section.name, len(section.jobs))
		for _, j := range section.jobs {
			fmt.Fprintf(md, "- %s", jobLink(j))
			if j.Quarantined != "" {
				fmt.Fprintf(md, ": %s", markdownCell(j.Quarantined))
			}
			fmt.Fprintln(md)
		}
		if len(section.jobs) == 0 {
			fmt.Fprintln(md, "none")
		}
		fmt.Fprintln(md)
	}
}
