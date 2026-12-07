package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWeekIndex(t *testing.T) {
	epoch, _ := time.Parse("2006-01-02", "2026-11-30")
	for _, tc := range []struct {
		at   string
		want int64
	}{{"2026-12-06T23:59:59Z", 0}, {"2026-12-07T00:00:00Z", 1}, {"2026-11-29T23:59:59Z", -1}, {"2027-01-04T00:00:00Z", 5}, {"2026-12-06T19:00:00-05:00", 1}} {
		at, _ := time.Parse(time.RFC3339, tc.at)
		if got := WeekIndex(at, epoch); got != tc.want {
			t.Errorf("%s: %d != %d", tc.at, got, tc.want)
		}
	}
}
func TestV2SelectionPolicies(t *testing.T) {
	for _, tc := range []struct {
		mode, candidates string
		n                int
	}{{"all", "shapes: [n1-standard-4, n2-standard-4]", 4}, {"each_group", "groups: [scsi]", 2}, {"one_per_image", "groups: [scsi]", 2}, {"one_image", "shapes: [n1-standard-4]", 1}} {
		c, err := loadYAML(t, strings.Replace(strings.Replace(v2Fixture, "selection: one_per_image", "selection: "+tc.mode, 1), "groups: [scsi]", tc.candidates, 1))
		if err != nil {
			t.Fatal(err)
		}
		jobs, err := ExpandV2(c, JobFilter{}, 0)
		if err != nil || len(jobs) != tc.n {
			t.Fatalf("%s: %d %v", tc.mode, len(jobs), err)
		}
	}
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		w      int64
		shapes []string
	}{{0, []string{"n1-standard-4", "n2-standard-4"}}, {1, []string{"n2-standard-4", "n1-standard-4"}}, {-1, []string{"n2-standard-4", "n1-standard-4"}}} {
		jobs, err := ExpandV2(c, JobFilter{}, tc.w)
		if err != nil {
			t.Fatal(err)
		}
		for i, j := range jobs {
			if j.Shape != tc.shapes[i] {
				t.Errorf("week %d image%d shape %s", tc.w, i, j.Shape)
			}
		}
	}
}
func TestV2FilteredPlanIsSubset(t *testing.T) {
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []int64{-1, 0, 1, 12} {
		full, err := ExpandV2(c, JobFilter{}, w)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range []JobFilter{{Images: []string{"rocky-linux-9"}}, {Suites: []string{"ssh"}}, {Shapes: []string{"n2-*"}}, {Configs: []string{"software"}}} {
			got, err := ExpandV2(c, f, w)
			if err != nil {
				t.Fatal(err)
			}
			var want []Job
			for _, j := range full {
				if f.admits(j) {
					want = append(want, j)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("week %d: filtered plan differs", w)
			}
		}
	}
	c.V2.Matrix[0].Selection = "one_image"
	c.V2.Matrix[0].Groups = nil
	c.V2.Matrix[0].Shapes = []string{"n1-standard-4"}
	jobs, err := ExpandV2(c, JobFilter{Images: []string{"rocky-linux-9"}}, 0)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("reselected image: %v %v", jobs, err)
	}
}
func TestV2IdentityAndCoverage(t *testing.T) {
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	p := c.V2.Matrix[0]
	p.Name = "duplicate"
	c.V2.Matrix = append(c.V2.Matrix, p)
	if _, err := ExpandV2(c, JobFilter{Configs: []string{"software"}}, 0); err == nil {
		t.Fatal("accepted semantic duplicate hidden by filter")
	}
	c.V2.Matrix[1].Variant = "other"
	jobs, err := ExpandV2(c, JobFilter{}, 0)
	if err != nil || len(jobs) != 4 {
		t.Fatalf("variant: %d %v", len(jobs), err)
	}
	ids := map[string]bool{}
	for _, j := range jobs {
		if ids[j.ID] {
			t.Fatal("duplicate ID")
		}
		ids[j.ID] = true
	}
	c.V2.Matrix = c.V2.Matrix[:1]
	c.Rules = []Rule{{Drop: &DropRule{Shapes: []string{"n1-*"}}}}
	if _, err := ExpandV2(c, JobFilter{}, 0); err == nil {
		t.Fatal("drop rule silently removed coverage")
	}
}
