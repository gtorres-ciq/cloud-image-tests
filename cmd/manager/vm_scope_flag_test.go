// cmd/manager/vm_scope_flag_test.go
package main

import (
	"flag"
	"testing"
)

func TestVMScopeFlagRegisters(t *testing.T) {
	// The init() registration must expose the flag on the default FlagSet
	// so citrun's capability probe (ParseManagerHelp over -help output)
	// sees it.
	if f := flag.CommandLine.Lookup("vm_scope"); f == nil {
		t.Fatal("-vm_scope not registered on the default flag set")
	}
}

func TestVMScopeFlagSet(t *testing.T) {
	var f vmScopesFlag
	const cloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
	if err := f.Set(cloudPlatform); err != nil {
		t.Fatalf("valid scope rejected: %v", err)
	}
	if err := f.Set("https://www.googleapis.com/auth/devstorage.read_only"); err != nil {
		t.Fatalf("second scope rejected: %v", err)
	}
	if len(f) != 2 || f[0] != cloudPlatform {
		t.Errorf("scopes not stored in order: %v", f)
	}
	if s := f.String(); s != cloudPlatform+",https://www.googleapis.com/auth/devstorage.read_only" {
		t.Errorf("String() not comma-joined: %q", s)
	}

	for _, bad := range []string{
		"cloud-platform",             // not a URL
		"https://evil.example/auth",  // not googleapis
		"",                           // empty
	} {
		var g vmScopesFlag
		if err := g.Set(bad); err == nil {
			t.Errorf("Set(%q) should fail", bad)
		}
	}
}
