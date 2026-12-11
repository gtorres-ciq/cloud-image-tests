// cmd/citrun/vm_metadata_test.go
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if got := requiredRunnerOptions("", nil); got != nil {
		t.Errorf("no options: want nil, got %v", got)
	}
	if got := requiredRunnerOptions("/s.sh", nil); strings.Join(got, ",") != "custom_startup_script" {
		t.Errorf("startup only: got %v", got)
	}
	var f vmMetadataFilesFlag
	_ = f.Set("repo-auth=/a")
	if got := requiredRunnerOptions("", f); strings.Join(got, ",") != "vm_metadata_file" {
		t.Errorf("metadata only: got %v", got)
	}
	if got := requiredRunnerOptions("/s.sh", f); strings.Join(got, ",") != "custom_startup_script,vm_metadata_file" {
		t.Errorf("both: got %v", got)
	}
}

func TestBuildDockerArgsVMMetadataFiles(t *testing.T) {
	d := &DockerExecutor{Project: "p", RunID: "r1", Image: "cloud-image-tests",
		VMMetadataFiles: map[string]string{"repo-auth": "/work/repo-auth", "aaa-other": "/work/aaa"}}
	job := Job{ID: "j1", Suite: "ssh", Timeout: Duration(1e9)}
	got := strings.Join(buildDockerArgs(d, job, "z", "/d"), " ")
	if !strings.Contains(got, "-vm_metadata_file aaa-other=/curpath/aaa-other -vm_metadata_file repo-auth=/curpath/repo-auth") {
		t.Errorf("vm metadata args missing or unsorted: %s", got)
	}
	d.VMMetadataFiles = nil
	if s := strings.Join(buildDockerArgs(d, job, "z", "/d"), " "); strings.Contains(s, "vm_metadata_file") {
		t.Errorf("no metadata files must omit the manager flag, got: %s", s)
	}
}

func TestStageVMFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "creds")
	if err := os.WriteFile(src, []byte("user\npass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "repo-auth")
	if err := stageVMFile(src, dst, 0o600); err != nil {
		t.Fatalf("stageVMFile: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("staged file mode %v, want 0600 (credentials)", info.Mode().Perm())
	}
	content, _ := os.ReadFile(dst)
	if string(content) != "user\npass\n" {
		t.Errorf("staged content %q", content)
	}
	if err := stageVMFile(filepath.Join(dir, "missing"), dst, 0o600); err == nil {
		t.Error("missing source should fail")
	}
}
