package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestV2ManagerArgs(t *testing.T) {
	caps := map[string]bool{"lssd_skip_vm": true, "lssd_metal_machine_type": false, "project": false, "filter": false}
	for _, args := range [][]string{{"-lssd_skip_vm=true"}, {"--lssd_skip_vm"}, {"-lssd_metal_machine_type", "a value;$(literal)"}, {"-lssd_metal_machine_type=shape"}} {
		if err := ValidateManagerArgs(args, caps); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{{"--project=other"}, {"-filter", ".*"}, {"--images", "other"}, {"-x86_shape=n1"}, {"--zones=x"}, {"-timeout=1s"}, {"--parallel_count=9"}, {"--out_path=/elsewhere"}, {"-custom_startup_script=x"}, {"-help"}, {"--"}, {"positional"}, {"-unknown=true"}, {"-lssd_skip_vm=true", "--lssd_skip_vm=false"}, {"-lssd_skip_vm=bad"}, {"-lssd_metal_machine_type"}, {"-lssd_skip_vm", "false"}} {
		if err := ValidateManagerArgs(args, caps); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
func TestV2ManagerCapabilities(t *testing.T) {
	help := []byte("Usage of /manager:\n  -project string\n    project\n  -filter string\n    suite\n  -lssd_skip_vm\n    skip VM\n  -lssd_metal_machine_type string\n    shape\n")
	caps, err := ParseManagerHelp(help)
	if err != nil {
		t.Fatal(err)
	}
	if !caps["lssd_skip_vm"] || caps["lssd_metal_machine_type"] {
		t.Fatalf("bad capabilities: %v", caps)
	}
	for _, bad := range []string{"", "error pulling image", "  -lssd_skip_vm\n", "Usage of /manager:\n  -lssd_skip_vm\n"} {
		if _, err := ParseManagerHelp([]byte(bad)); err == nil {
			t.Fatal("accepted incomplete help")
		}
	}
}
func TestV2ManagerArgv(t *testing.T) {
	job := Job{ID: "id", Suite: "lssd", Image: "image", Shape: "c4-metal", Arch: "x86", ManagerArgs: []string{"-lssd_skip_vm=true", "-lssd_metal_machine_type=a;$(literal)"}}
	got := buildDockerArgs(&DockerExecutor{Image: "manager", Project: "p"}, job, "zone", t.TempDir())
	if !reflect.DeepEqual(got[len(got)-2:], job.ManagerArgs) {
		t.Fatalf("arguments lost or shell-expanded: %v", got)
	}
	c, err := loadYAML(t, strings.Replace(v2Fixture, "timeout: 20m}", "timeout: 20m, manager_args: [\"-lssd_skip_vm=true\"]}", 1))
	if err != nil {
		t.Fatal(err)
	}
	c.V2.Matrix[0].ManagerArgs = []string{}
	jobs, err := ExpandV2(c, JobFilter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs[0].ManagerArgs) != 0 {
		t.Fatal("empty policy list did not clear suite default")
	}
}
