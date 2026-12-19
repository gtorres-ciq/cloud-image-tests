// cmd/citrun/report_test.go
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func reportFixture(t *testing.T) (*RunState, string) {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	mk := func(id, cfgName string) Job {
		return Job{ID: id, Config: cfgName, BaseImage: "img", Shape: "shp", Suite: strings.Split(id, "_")[0]}
	}
	st := NewRunState("r", now, []Job{mk("ssh_1", "x86"), mk("net_1", "x86"), mk("cvm_1", "arm"), mk("disk_1", "x86"), mk("infra_1", "x86")})
	p := st.Jobs["ssh_1"]
	p.Status = StatusPassed
	p.Attempts = []Attempt{
		{Zone: "europe-west1-b", Start: now, End: now.Add(2 * time.Minute), WallSeconds: 120, Result: ClassStockout},
		{Zone: "us-central1-c", Start: now, End: now.Add(7 * time.Minute), WallSeconds: 420, Result: ClassPass},
	}
	f := st.Jobs["net_1"]
	f.Status = StatusFailedReal
	f.Attempts = []Attempt{{Zone: "z", WallSeconds: 60, Result: ClassFail}}
	jd := filepath.Join(dir, "jobs", "net_1")
	os.MkdirAll(jd, 0o755)
	os.WriteFile(filepath.Join(jd, "junit.xml"),
		[]byte(`<testsuites><testsuite><testcase name="TestNIC"><failure message="nic count wrong"/></testcase></testsuite></testsuites>`), 0o644)
	// A second failed_real job whose junit has multiple failing testcases and
	// a CDATA-body detail (the shape the manager writes when a VM dies
	// mid-suite: one <failure> per testcase, message attribute empty).
	m := st.Jobs["cvm_1"]
	m.Status = StatusFailedReal
	m.Attempts = []Attempt{{Zone: "z", WallSeconds: 60, Result: ClassFail}}
	mjd := filepath.Join(dir, "jobs", "cvm_1")
	os.MkdirAll(mjd, 0o755)
	os.WriteFile(filepath.Join(mjd, "junit.xml"),
		[]byte(`<testsuites><testsuite>`+
			`<testcase name="TestBootA"><failure message="" type="Failure"><![CDATA[VM died mid-suite]]></failure></testcase>`+
			`<testcase name="TestBootB"><failure message="" type="Failure"><![CDATA[VM died mid-suite]]></failure></testcase>`+
			`<testcase name="TestBootC"><failure message="" type="Failure"><![CDATA[VM died mid-suite]]></failure></testcase>`+
			`<testcase name="TestSkipped"><skipped message="not applicable"/></testcase>`+
			`</testsuite></testsuites>`), 0o644)
	i := st.Jobs["disk_1"]
	i.Status = StatusFailedInfra
	i.Attempts = []Attempt{{Zone: "z", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"}}
	// Quarantine overrides failure status on disk_1; the infra job itself is
	// a dedicated record so the Infra Failures section still renders.
	st.Jobs["disk_1"].Status = StatusQuarantined
	st.Jobs["disk_1"].Job.Quarantined = "known bad"
	st.Jobs["infra_1"].Status = StatusFailedInfra
	st.Jobs["infra_1"].Attempts = []Attempt{{Zone: "z", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"}}
	return st, dir
}

func TestBuildReport(t *testing.T) {
	st, dir := reportFixture(t)
	md, csv := BuildReport(st, dir, 5)
	for _, want := range []string{
		"x86", "passed 1", // per-config summary
		"nic count wrong",              // junit message surfaced for real failure
		"ZONE_RESOURCE_POOL_EXHAUSTED", // infra detail
		"europe-west1: 1",              // stockout by region
		"shp: 3",                       // stockout by shape (2 infra jobs + ssh flake)
		"shp/europe-west1: 1",          // stockout by shape/region combo
		"ssh_1",                        // flake listed (passed after stockout)
		"VM died mid-suite",            // CDATA detail for multi-failure job
		"TestBootA",                    // failed testcases enumerated
		"(3 failed tests)",             // count matches junit testcase count
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
	// The skipped testcase must not appear in the failed list.
	if strings.Contains(md, "TestSkipped") {
		t.Errorf("skipped testcase leaked into failure list:\n%s", md)
	}
	if !strings.Contains(csv, "config,image,shape,suite,status,attempts,wall_seconds,zones,reason") {
		t.Errorf("csv header wrong")
	}
	if !strings.Contains(csv, "x86,img,shp,ssh,passed,2,540,europe-west1-b us-central1-c,") {
		t.Errorf("csv row wrong:\n%s", csv)
	}
	// failed_real reason prefers junit: "<first failing test>: <detail>".
	if !strings.Contains(csv, "arm,img,shp,cvm,failed_real,1,60,z,TestBootA: VM died mid-suite") {
		t.Errorf("csv failed_real reason wrong:\n%s", csv)
	}
}

// TestReportStockoutSweepCoverage: stockout groups drop the misleading
// last-attempt region and state, per job, how much of the configured zone set
// the sweeps actually covered - the evidence that a sweep visited every
// eligible zone (and which zones placement never allowed).
func TestReportStockoutSweepCoverage(t *testing.T) {
	st, dir := reportFixture(t)
	rec := st.Jobs["infra_1"]
	rec.Job.Zones = []string{"us-east1-b", "us-east1-c", "us-east1-d", "us-east5-a"}
	rec.StockoutRounds = 2
	rec.Attempts = []Attempt{
		{Zone: "us-east1-b", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"},
		{Zone: "us-east1-c", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"},
		{Zone: "us-east1-d", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"},
		{Zone: "us-east1-b", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"},
		{Zone: "us-east1-c", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"},
		{Zone: "us-east1-d", Result: ClassStockout, Detail: "ZONE_RESOURCE_POOL_EXHAUSTED"},
	}
	md, _ := BuildReport(st, dir, 5)
	for _, want := range []string{
		"stockout / SHP - 1 jobs",
		"2 completed sweeps across 3 of 4 configured zones (6 attempts)",
		"zones never attempted: us-east5-a",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in report:\n%s", want, md)
		}
	}
	if strings.Contains(md, "stockout / SHP / ") {
		t.Error("stockout group must not carry a single-region label")
	}
}

// TestReportASCIIOnly: the report travels through Jenkins text/plain artifact
// views and consoles that assume a single-byte charset; non-ASCII bytes render
// as mojibake there. Generated output stays ASCII.
func TestReportASCIIOnly(t *testing.T) {
	st, dir := reportFixture(t)
	md, _ := BuildReport(st, dir, 5)
	for i, r := range md {
		if r >= 0x7F {
			t.Errorf("non-ASCII rune %q at offset %d:\n%s", r, i, md)
		}
	}
}

func TestWriteReportFiles(t *testing.T) {
	st, dir := reportFixture(t)
	if err := writeReportFiles(dir, st, 5); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"report.md", "report.csv"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err != nil || fi.Size() == 0 {
			t.Errorf("%s missing/empty: %v", f, err)
		}
	}
}

func TestReportReadableDiagnostics(t *testing.T) {
	st, dir := reportFixture(t)
	st.Jobs["infra_1"].Job.Shape = "z4d-highmem-16-standardlssd"
	st.Jobs["infra_1"].Attempts = []Attempt{{Zone: "us-east5-b", Result: ClassQuota, Detail: "QUOTA_EXCEEDED\nMessage: Quota 'LOCAL_SSD_TOTAL_GB_PER_VM_FAMILY' exceeded. Limit: 0.0 in region us-east5"}}
	second := *st.Jobs["infra_1"]
	second.Job.ID = "opaque-second"
	second.Job.Suite = "metadata"
	st.Jobs[second.Job.ID] = &second
	st.Order = append(st.Order, second.Job.ID)
	md, _ := BuildReport(st, dir, 5)
	for _, want := range []string{"passed 1", "test failures 2", "infrastructure failures 2", "quarantined 1", "TestNIC", "net / img / shp", "2 jobs", "LOCAL_SSD_TOTAL_GB_PER_VM_FAMILY", "us-east5", "9m 0s", "7m 0s", "2m 0s", "Passed after infrastructure retries", "1 stockout", "passed in us-central1-c"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in report:\n%s", want, md)
		}
	}
	if strings.Contains(md, "- ssh_1:") || strings.Contains(md, "## Flakes") {
		t.Error("opaque labels or misleading flakes heading remain")
	}
	if strings.Count(md, "Limit: 0.0") != 1 {
		t.Error("same quota diagnostic should be shown once per cause")
	}
}

func TestReportRetryCategories(t *testing.T) {
	st, dir := reportFixture(t)
	st.Jobs["ssh_1"].Attempts[0].Result = ClassFail
	md, _ := BuildReport(st, dir, 5)
	if !strings.Contains(md, "Passed after test retries") || !strings.Contains(md, "1 fail") {
		t.Fatal(md)
	}
	infra := strings.Split(strings.Split(md, "## Passed after infrastructure retries")[1], "##")[0]
	if strings.Contains(infra, "ssh / img") {
		t.Fatal("test retry mislabeled as infrastructure retry")
	}
}

func TestReportSeparatesSkippedEvidence(t *testing.T) {
	st, dir := reportFixture(t)
	st.Plan = &PlanMetadata{SchemaVersion: 2}
	for _, id := range []string{"ssh_1", "infra_1"} {
		d := filepath.Join(dir, "jobs", id)
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "junit.xml"), []byte(`<testsuites><testsuite><testcase name="one"><skipped/></testcase></testsuite></testsuites>`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	md, _ := BuildReport(st, dir, 5)
	for _, want := range []string{"All-skipped jobs (1)", "ssh / img / shp", "Infrastructure-blocked jobs (1)", "Quarantined jobs (1)", "known bad"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q: %s", want, md)
		}
	}
}

func TestGroupedQuotaPreservesDistinctLimits(t *testing.T) {
	st, dir := reportFixture(t)
	first := st.Jobs["infra_1"]
	first.Attempts = []Attempt{{Zone: "us-east5-b", Result: ClassQuota, Detail: "Quota 'LOCAL_SSD_TOTAL_GB_PER_VM_FAMILY' exceeded. Limit: 0 in region us-east5"}}
	second := *first
	second.Job.ID = "another"
	second.Attempts = []Attempt{{Zone: "us-east5-c", Result: ClassQuota, Detail: "Quota 'LOCAL_SSD_TOTAL_GB_PER_VM_FAMILY' exceeded. Limit: 3500 in region us-east5"}}
	st.Order = append(st.Order, "another")
	st.Jobs["another"] = &second
	md, _ := BuildReport(st, dir, 5)
	for _, want := range []string{"2 jobs", "Limit: 0", "Limit: 3500"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q", want)
		}
	}
}
