// vm_metadata_test.go
package imagetest

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestValidateVMMetadataKey(t *testing.T) {
	for _, good := range []string{"repo-auth", "a", "Foo_bar-9", "nonfree-repo-auth"} {
		if err := ValidateVMMetadataKey(good); err != nil {
			t.Errorf("key %q should validate: %v", good, err)
		}
	}
	for _, bad := range []string{
		"", "/escape", "../escape", "has space", "has=equals", "1starts-digit",
		"startup-script", "startup-script-url", "shutdown-script", "shutdown-script-url",
		"windows-startup-script-ps1", "windows-shutdown-script-ps1", "windows-shutdown-script-url",
		"sysprep-specialize-script-url", "ssh-keys", "user-data", "google-logging-enabled",
		"_test_vmname", "_test_suite_name",
	} {
		if err := ValidateVMMetadataKey(bad); err == nil {
			t.Errorf("key %q should be rejected", bad)
		}
	}
}

func TestLoadVMMetadataFiles(t *testing.T) {
	dir := t.TempDir()
	authFile := filepath.Join(dir, "repo-auth")
	if err := os.WriteFile(authFile, []byte("user\npass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	emptyFile := filepath.Join(dir, "empty")
	if err := os.WriteFile(emptyFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	md, err := LoadVMMetadataFiles(map[string]string{"repo-auth": authFile})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if md["repo-auth"] != "user\npass\n" {
		t.Errorf("content mismatch: %q", md["repo-auth"])
	}

	if _, err := LoadVMMetadataFiles(map[string]string{"repo-auth": filepath.Join(dir, "missing")}); err == nil {
		t.Error("missing file should fail")
	}
	if _, err := LoadVMMetadataFiles(map[string]string{"repo-auth": emptyFile}); err == nil {
		t.Error("empty file should fail")
	}
	if _, err := LoadVMMetadataFiles(map[string]string{"startup-script": authFile}); err == nil {
		t.Error("reserved key should fail")
	}
	if _, err := LoadVMMetadataFiles(map[string]string{"repo-auth": ""}); err == nil {
		t.Error("empty path should fail")
	}
}

func TestSortedVMMetadataKeys(t *testing.T) {
	got := SortedVMMetadataKeys(map[string]string{"b": "1", "a": "2", "c": "3"})
	if !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("keys not sorted: %v", got)
	}
}

func TestApplyVMMetadata(t *testing.T) {
	tw := &TestWorkflow{vmMetadata: map[string]string{"repo-auth": "user\npass\n"}}
	md := map[string]string{"startup-script": "#!/bin/sh\n", "_test_vmname": "vm"}
	tw.applyVMMetadata(md)
	if md["repo-auth"] != "user\npass\n" {
		t.Errorf("repo-auth not staged: %v", md)
	}
	if md["startup-script"] != "#!/bin/sh\n" || md["_test_vmname"] != "vm" {
		t.Errorf("existing keys clobbered: %v", md)
	}
	// Nil map (no files staged) is a no-op, not a panic.
	tw2 := &TestWorkflow{}
	md2 := map[string]string{"a": "b"}
	tw2.applyVMMetadata(md2)
	if len(md2) != 1 || md2["a"] != "b" {
		t.Errorf("nil vmMetadata should be a no-op: %v", md2)
	}
}
