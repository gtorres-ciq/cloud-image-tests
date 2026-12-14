// cmd/citrun/vm_scope_test.go
package main

import (
	"strings"
	"testing"
)

func TestVMScopeFlagSet(t *testing.T) {
	var f vmScopesFlag
	const cloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
	if err := f.Set(cloudPlatform); err != nil {
		t.Fatalf("valid scope rejected: %v", err)
	}
	if len(f) != 1 || f[0] != cloudPlatform {
		t.Errorf("scope not stored: %v", f)
	}

	for _, bad := range []string{
		"cloud-platform",            // not a URL
		"https://evil.example/auth", // not googleapis
		"",                          // empty
	} {
		var g vmScopesFlag
		if err := g.Set(bad); err == nil {
			t.Errorf("Set(%q) should fail", bad)
		}
	}
}

func TestRequiredRunnerOptionsIncludeVMScope(t *testing.T) {
	const cloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
	req := requiredRunnerOptions("", nil, []string{cloudPlatform})
	if len(req) != 1 || req[0] != "vm_scope" {
		t.Errorf("vm_scope not required for the manager image: %v", req)
	}
	// No scopes: no requirement.
	if req := requiredRunnerOptions("", nil, nil); len(req) != 0 {
		t.Errorf("no scopes must not require manager flags: %v", req)
	}
}

func TestBuildDockerArgsVMScope(t *testing.T) {
	const cloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
	d := &DockerExecutor{Project: "p", RunID: "r1", Image: "cloud-image-tests",
		VMScopes: []string{cloudPlatform}}
	job := Job{ID: "j1", Suite: "ssh", Timeout: Duration(60000000000)}
	got := strings.Join(buildDockerArgs(d, job, "z", "/d"), " ")
	if !strings.Contains(got, "-vm_scope "+cloudPlatform) {
		t.Errorf("scope not passed to manager, got: %s", got)
	}

	d.VMScopes = nil
	if s := strings.Join(buildDockerArgs(d, job, "z", "/d"), " "); strings.Contains(s, "vm_scope") {
		t.Errorf("no scopes must omit the manager flag, got: %s", s)
	}
}
