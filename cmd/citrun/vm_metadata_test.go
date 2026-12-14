// cmd/citrun/vm_metadata_test.go
package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVMMetadataFilesFlagSet(t *testing.T) {
	var f vmMetadataFilesFlag
	if err := f.Set("repo-auth=/work/repo-auth"); err != nil {
		t.Fatalf("valid pair rejected: %v", err)
	}
	if err := f.Set("repo-auth2=/work/other"); err != nil {
		t.Fatalf("second pair rejected: %v", err)
	}
	if f["repo-auth"] != "/work/repo-auth" || f["repo-auth2"] != "/work/other" {
		t.Errorf("pairs not stored: %v", f)
	}
	if s := f.String(); s != "repo-auth,repo-auth2" {
		t.Errorf("String() not sorted keys: %q", s)
	}

	for _, bad := range []string{
		"noequals",             // no '=' separator
		"startup-script=/evil", // framework-reserved key
		"_test_vmname=/evil",   // framework prefix
		"bad key=/path",        // invalid characters
		"/path/escape=/path",   // key usable as filename escape
		"repo-auth=",           // empty path
	} {
		var g vmMetadataFilesFlag
		if err := g.Set(bad); err == nil {
			t.Errorf("Set(%q) should fail", bad)
		}
	}
}

func TestRequiredRunnerOptions(t *testing.T) {
	if got := requiredRunnerOptions("", nil, nil); got != nil {
		t.Errorf("no options: want nil, got %v", got)
	}
	if got := requiredRunnerOptions("/s.sh", nil, nil); strings.Join(got, ",") != "custom_startup_script" {
		t.Errorf("startup only: got %v", got)
	}
	var f vmMetadataFilesFlag
	_ = f.Set("repo-auth=/a")
	if got := requiredRunnerOptions("", f, nil); strings.Join(got, ",") != "vm_metadata_file" {
		t.Errorf("metadata only: got %v", got)
	}
	if got := requiredRunnerOptions("/s.sh", f, nil); strings.Join(got, ",") != "custom_startup_script,vm_metadata_file" {
		t.Errorf("both: got %v", got)
	}
}

func TestBuildDockerArgsVMMetadataFiles(t *testing.T) {
	d := &DockerExecutor{Project: "p", RunID: "r1", Image: "cloud-image-tests",
		VMMetadataFiles: map[string]string{"repo-auth": "/work/repo-auth", "aaa-other": "/work/aaa"}}
	job := Job{ID: "j1", Suite: "ssh", Timeout: Duration(1e9)}
	args := buildDockerArgs(d, job, "z", "/d")
	got := strings.Join(args, " ")
	// Each source is bind-mounted read-only from the host, outside the job
	// dir, so the credential never lands in the uploaded run dir.
	for _, mount := range []string{
		"-v /work/aaa:" + vmMetadataMountDir + "/aaa-other:ro,z",
		"-v /work/repo-auth:" + vmMetadataMountDir + "/repo-auth:ro,z",
	} {
		if !strings.Contains(got, mount) {
			t.Errorf("missing read-only mount %q: %s", mount, got)
		}
	}
	image := -1
	for i, a := range args {
		if a == "cloud-image-tests" {
			image = i
			break
		}
	}
	if mount := strings.Index(got, vmMetadataMountDir); image < 0 || mount > strings.Index(got, " cloud-image-tests ") {
		t.Errorf("metadata mounts must be docker options before the image: %s", got)
	}
	if !strings.Contains(got, "-vm_metadata_file aaa-other="+vmMetadataMountDir+"/aaa-other -vm_metadata_file repo-auth="+vmMetadataMountDir+"/repo-auth") {
		t.Errorf("vm metadata args missing or unsorted: %s", got)
	}
	if strings.Contains(got, "/curpath/repo-auth") {
		t.Errorf("metadata must not be read from the job dir: %s", got)
	}
	d.VMMetadataFiles = nil
	if s := strings.Join(buildDockerArgs(d, job, "z", "/d"), " "); strings.Contains(s, "vm_metadata_file") || strings.Contains(s, vmMetadataMountDir) {
		t.Errorf("no metadata files must omit the mount and the manager flag, got: %s", s)
	}
}

// fakeDocker puts a docker stub that exits 0 first on PATH.
func fakeDocker(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestRunKeepsVMMetadataOutOfJobDir(t *testing.T) {
	fakeDocker(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "creds")
	if err := os.WriteFile(src, []byte("u\np"), 0o600); err != nil {
		t.Fatal(err)
	}
	jobDir := filepath.Join(dir, "job")
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A copy staged by an older citrun (resumed or rerun run dir) is removed
	// so it is not uploaded again with the run dir.
	stale := filepath.Join(jobDir, "repo-auth")
	if err := os.WriteFile(stale, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &DockerExecutor{Project: "p", RunID: "r1", Image: "img",
		VMMetadataFiles: map[string]string{"repo-auth": src}}
	d.Run(context.Background(), Job{ID: "j1", Suite: "ssh", Timeout: Duration(time.Second)}, "z", jobDir)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("job dir must not hold the metadata file after Run (err=%v)", err)
	}
}

func TestRunRejectsMissingVMMetadataFile(t *testing.T) {
	fakeDocker(t)
	dir := t.TempDir()
	d := &DockerExecutor{Project: "p", RunID: "r1", Image: "img",
		VMMetadataFiles: map[string]string{"repo-auth": filepath.Join(dir, "missing")}}
	// docker -v would create a missing source as a directory; fail first.
	res := d.Run(context.Background(), Job{ID: "j1", Suite: "ssh", Timeout: Duration(time.Second)}, "z", dir)
	if res.Classification != ClassError || !strings.Contains(res.Detail, "VM metadata file") {
		t.Errorf("missing metadata source: got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Errorf("missing source must not be created (err=%v)", err)
	}
}
