// vm_scopes_test.go
package imagetest

import (
	"testing"

	daisy "github.com/GoogleCloudPlatform/compute-daisy"
	compute "google.golang.org/api/compute/v1"
)

func TestValidateVMScope(t *testing.T) {
	for _, good := range []string{
		"https://www.googleapis.com/auth/cloud-platform",
		"https://www.googleapis.com/auth/devstorage.read_only",
	} {
		if err := ValidateVMScope(good); err != nil {
			t.Errorf("scope %q should validate: %v", good, err)
		}
	}
	for _, bad := range []string{
		"",                                     // empty
		"cloud-platform",                       // not a URL
		"https://evil.example/auth/x",           // not googleapis
		"https://www.googleapis.com/auth/",      // empty scope name
		"https://www.googleapis.com/auth/a b",   // whitespace in scope
		"http://www.googleapis.com/auth/x",      // not https
	} {
		if err := ValidateVMScope(bad); err == nil {
			t.Errorf("scope %q should be rejected", bad)
		}
	}
}

// newScopeTestWorkflow builds the minimal TestWorkflow needed to exercise
// the VM-creation paths: a fresh daisy workflow, an image, and stored VM
// scopes (as newTestWorkflow would leave them).
func newScopeTestWorkflow(scopes ...string) *TestWorkflow {
	return &TestWorkflow{
		Name:     "scope-test",
		Image:    &compute.Image{},
		wf:       daisy.New(),
		counter:  1,
		opts:     &TestWorkflowOpts{},
		vmScopes: scopes,
	}
}

func scopeSet(scopes []string) map[string]bool {
	set := map[string]bool{}
	for _, s := range scopes {
		set[s] = true
	}
	return set
}

func TestAddNewVMStepAppendsVMScopes(t *testing.T) {
	const cloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
	tw := newScopeTestWorkflow(cloudPlatform)
	disks := []*compute.Disk{{Name: "boot"}}
	_, instance, err := tw.addNewVMStep(disks, nil)
	if err != nil {
		t.Fatalf("addNewVMStep: %v", err)
	}
	scopes := scopeSet(instance.Scopes)
	if !scopes["https://www.googleapis.com/auth/devstorage.read_write"] {
		t.Errorf("devstorage scope lost: %v", instance.Scopes)
	}
	if !scopes[cloudPlatform] {
		t.Errorf("VM scope missing from new-VM step: %v", instance.Scopes)
	}
}

func TestAppendCreateVMStepAppendsVMScopes(t *testing.T) {
	const cloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
	tw := newScopeTestWorkflow(cloudPlatform)
	tw.MachineType = &compute.MachineType{Name: "n1-standard-4"}
	disks := []*compute.Disk{{Name: "boot"}}
	_, instance, err := tw.appendCreateVMStep(disks, nil)
	if err != nil {
		t.Fatalf("appendCreateVMStep: %v", err)
	}
	if !scopeSet(instance.Scopes)[cloudPlatform] {
		t.Errorf("VM scope missing from append step: %v", instance.Scopes)
	}
}

func TestVMScopesDeduplicated(t *testing.T) {
	const devstorage = "https://www.googleapis.com/auth/devstorage.read_write"
	tw := newScopeTestWorkflow(devstorage) // suite already requests devstorage
	disks := []*compute.Disk{{Name: "boot"}}
	_, instance, err := tw.addNewVMStep(disks, nil)
	if err != nil {
		t.Fatalf("addNewVMStep: %v", err)
	}
	count := 0
	for _, s := range instance.Scopes {
		if s == devstorage {
			count++
		}
	}
	if count != 1 {
		t.Errorf("devstorage scope duplicated: %v", instance.Scopes)
	}
}

func TestNoVMScopesLeavesScopesUnchanged(t *testing.T) {
	tw := newScopeTestWorkflow()
	disks := []*compute.Disk{{Name: "boot"}}
	_, instance, err := tw.addNewVMStep(disks, nil)
	if err != nil {
		t.Fatalf("addNewVMStep: %v", err)
	}
	if len(instance.Scopes) != 1 || instance.Scopes[0] != "https://www.googleapis.com/auth/devstorage.read_write" {
		t.Errorf("unexpected scopes without -vm_scope: %v", instance.Scopes)
	}
}
