// cmd/manager/vm_metadata_flag_test.go
package main

import (
	"flag"
	"testing"
)

func TestVMMetadataFileFlagRegisters(t *testing.T) {
	// The init() registration must expose the flag on the default FlagSet
	// so citrun's capability probe (ParseManagerHelp over -help output)
	// sees it.
	fs := flag.CommandLine
	if f := fs.Lookup("vm_metadata_file"); f == nil {
		t.Fatal("-vm_metadata_file not registered on the default flag set")
	}
}

func TestVMMetadataFileFlagSet(t *testing.T) {
	var f vmMetadataFileFlag
	if err := f.Set("repo-auth=/work/repo-auth"); err != nil {
		t.Fatalf("valid pair rejected: %v", err)
	}
	if f["repo-auth"] != "/work/repo-auth" {
		t.Errorf("pair not stored: %v", f)
	}
	if err := f.Set("startup-script=/evil"); err == nil {
		t.Error("reserved key must be rejected")
	}
	if err := f.Set("repo-auth="); err == nil {
		t.Error("empty path must be rejected")
	}
	if err := f.Set("noseparator"); err == nil {
		t.Error("pair without = must be rejected")
	}
}
