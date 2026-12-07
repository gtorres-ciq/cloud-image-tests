package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const v2Fixture = `schema_version: 2
project: test
image_prefix: projects/images/global/images/family
rotation: {period: week, epoch: "2026-11-30"}
budgets:
  regions: {us-central1: {CPUS: 300, N2_CPUS: 300}}
zone_sets: {default: [us-central1-a]}
shapes:
  n1-standard-4: {arch: x86, cpus: 4, family: CPUS, zone_set: default}
  n2-standard-4: {arch: x86, cpus: 4, family: N2_CPUS, zone_set: default}
suites: {ssh: {vms: 1, timeout: 20m}}
image_sets:
  x86: {arch: x86, images: [rocky-linux-8, rocky-linux-9]}
hardware_groups: {scsi: [n1-standard-4, n2-standard-4]}
matrix:
  - {name: software, image_set: x86, suites: [ssh], selection: one_per_image, groups: [scsi]}
`

func loadYAML(t *testing.T, s string) (*Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "matrix.yaml")
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(p)
}
func TestSchemaVersionDispatch(t *testing.T) {
	c, err := loadYAML(t, v2Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if c.SafetyFactor != 1 {
		t.Fatalf("v2 default = %v, want 1", c.SafetyFactor)
	}
	c, err = loadYAML(t, "safety_factor: 0.98\n"+v2Fixture)
	if err != nil || c.SafetyFactor != 0.98 {
		t.Fatalf("override: %v %v", c, err)
	}
	v1 := strings.ReplaceAll(v2Fixture, "schema_version: 2\n", "")
	v1 = v1[:strings.Index(v1, "image_sets:")] + "matrix:\n  - {name: old, shapes: [n1-standard-4], images: [rocky-linux-8], suites: [ssh]}\n"
	v1 = strings.Replace(v1, "rotation: {period: week, epoch: \"2026-11-30\"}\n", "", 1)
	for _, s := range []string{v1, "schema_version: 1\n" + v1} {
		c, err := loadYAML(t, s)
		if err != nil || c.SafetyFactor != 0.8 {
			t.Fatalf("v1 default: %v %v", c, err)
		}
	}
	for _, s := range []string{strings.Replace(v2Fixture, "version: 2", "version: 0", 1), strings.Replace(v2Fixture, "version: 2", "version: 3", 1), strings.Replace(v2Fixture, "version: 2", "version: \"2\"", 1), v2Fixture + "unknown: true\n", v2Fixture + "---\nproject: second\n", v2Fixture + "project: duplicate\n", strings.Replace(v2Fixture, "version: 2", "version: 1", 1)} {
		if _, err := loadYAML(t, s); err == nil {
			t.Fatalf("accepted invalid YAML: %s", s)
		}
	}
}
func TestV2ConfigValidation(t *testing.T) {
	for _, tc := range []struct{ old, new string }{
		{"image_set: x86", "image_set: missing"}, {"groups: [scsi]", "groups: [missing]"}, {"suites: [ssh]", "suites: [unknown]"}, {"selection: one_per_image", "selection: unknown"},
		{"groups: [scsi]", "groups: []"}, {"images: [rocky-linux-8, rocky-linux-9]", "images: [rocky-linux-8]"}, {"images: [rocky-linux-8, rocky-linux-9]", "images: [rocky-linux-8, rocky-linux-8]"},
		{"arch: x86, images:", "arch: arm64, images:"}, {"epoch: \"2026-11-30\"", "epoch: \"2026-12-01\""}, {"period: week", "period: day"}, {"selection: one_per_image", "selection: all"},
		{"groups: [scsi]", "groups: [scsi], shapes: [n1-standard-4]"}, {"[n1-standard-4, n2-standard-4]", "[n1-standard-4, n1-standard-4]"}, {"suites: [ssh]", "suites: [ssh, ssh]"},
		{"selection: one_per_image, groups: [scsi]", "selection: all, shapes: [n1-standard-4], cpu_reservations: []"},
	} {
		t.Run(tc.new, func(t *testing.T) {
			if _, err := loadYAML(t, strings.Replace(v2Fixture, tc.old, tc.new, 1)); err == nil {
				t.Fatalf("accepted invalid mutation %s", tc.new)
			}
		})
	}
}
