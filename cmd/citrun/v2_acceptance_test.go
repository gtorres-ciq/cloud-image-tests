package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestV2DraftAcceptance(t *testing.T) {
	cfg, err := LoadConfig("testdata/citrun-image-v2.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SafetyFactor != 1 {
		t.Fatal("draft does not use v2 default")
	}
	for w := int64(-1); w < 504; w++ {
		jobs, err := ExpandV2(cfg, JobFilter{}, w)
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) != 598 {
			t.Fatalf("week%d: %d jobs", w, len(jobs))
		}
		if err := validatePlaceable(cfg, jobs); err != nil {
			t.Fatal(err)
		}
		q := 0
		per := map[string]int{}
		covered := map[string]map[string]bool{}
		for _, j := range jobs {
			if j.Quarantined != "" {
				q++
				if j.Config != "x86-metal-lssd" {
					t.Fatal("unexpected quarantine")
				}
			}
			if strings.Contains(j.BaseImage, "oot-gve") && j.Config != "u4s" && j.Config != "u4c" {
				t.Fatal("OOT leaked")
			}
			if j.Config == "x86-lssd-vm" && (j.CPUCost != 8 || len(j.ManagerArgs) != 1 || j.ManagerArgs[0] != "-lssd_skip_bare_metal=true") {
				t.Fatal("LSSD VM accounting/flags")
			}
			if strings.HasPrefix(j.Config, "x86-") && !strings.Contains(j.Config, "metal") {
				per[j.BaseImage]++
			}
			if strings.HasPrefix(j.Config, "arm-") && !strings.Contains(j.Config, "metal") {
				per[j.BaseImage]++
				if j.Suite == "cvm" || j.Suite == "lssd" || j.Suite == "vmspec" || j.Suite == "suspendresume" {
					t.Fatal("unsupported Arm suite")
				}
			}
			if covered[j.Config] == nil {
				covered[j.Config] = map[string]bool{}
			}
			covered[j.Config][j.Shape] = true
		}
		if q != 12 {
			t.Fatal(q)
		}
		for _, img := range cfg.V2.ImageSets["x86"].Images {
			if per[img] != 28 {
				t.Fatalf("%s count%d", img, per[img])
			}
		}
		for _, img := range cfg.V2.ImageSets["arm"].Images {
			if per[img] != 15 {
				t.Fatal(img, per[img])
			}
		}
		for _, p := range cfg.V2.Matrix {
			if p.Selection != "each_group" && p.Selection != "one_per_image" {
				continue
			}
			var candidates []string
			for _, g := range p.Groups {
				candidates = append(candidates, cfg.V2.HardwareGroups[g]...)
			}
			candidates = append(candidates, p.Shapes...)
			if len(covered[p.Name]) != len(candidates) {
				t.Fatal("missing full-run candidates", w, p.Name)
			}
		}
	}
}
func TestV1RealMatrixCompatibility(t *testing.T) {
	cfg, err := LoadConfig("testdata/citrun-image-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := ExpandJobs(cfg, JobFilter{})
	if err != nil || len(jobs) != 2330 {
		t.Fatalf("v1 %d %v", len(jobs), err)
	}
	for _, j := range jobs {
		if j.ID != j.BaseImage+"_"+j.Shape+"_"+j.Suite && j.Config != "u4s" && j.Config != "u4c" {
			t.Fatal("legacy ID changed", j.ID)
		}
	}
}
func TestV2PlanReport(t *testing.T) {
	cfg, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := ExpandV2(cfg, JobFilter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteV2Plan(&b, jobs, 0, true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"rotation_index=0", "partial", "software", "rocky-linux-8", "n1-standard-4", "scsi", "ssh", "default", "args=", "estimated", "deferred"} {
		if !strings.Contains(b.String(), text) {
			t.Fatalf("report missing %s: %s", text, b.String())
		}
	}
	b.Reset()
	if err := WriteV2Plan(&b, nil, 0, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "No jobs match") {
		t.Fatal("empty selection unexplained")
	}
	got, err := ExpandV2(cfg, JobFilter{Images: []string{"rocky-linux-9"}, Suites: []string{"ssh"}}, 0)
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], jobs[1]) {
		t.Fatal("actual filtered draft differs")
	}
}
