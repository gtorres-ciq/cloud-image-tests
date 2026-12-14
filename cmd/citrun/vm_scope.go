// vm_scope.go — -vm_scope flag for citrun.
//
// Repeated flag; each scope is passed through to the manager container
// (-vm_scope), which appends it to every test VM's access scopes. The
// motivating use: https://www.googleapis.com/auth/cloud-platform so the
// kernel-test guest startup script can fetch the Pulp repo credentials from
// Secret Manager with the test VM's own identity, instead of having the
// tester stage the reusable secret as instance metadata.

package main

import (
	"strings"

	imagetest "github.com/GoogleCloudPlatform/cloud-image-tests"
)

// vmScopesFlag collects repeated -vm_scope scope URLs.
type vmScopesFlag []string

func (f *vmScopesFlag) Set(s string) error {
	if err := imagetest.ValidateVMScope(s); err != nil {
		return err
	}
	*f = append(*f, s)
	return nil
}

func (f vmScopesFlag) String() string {
	return strings.Join(f, ",")
}

const vmScopesFlagUsage = "OAuth access scope appended to every test VM, passed through to the manager (e.g. https://www.googleapis.com/auth/cloud-platform for a guest startup script that calls Secret Manager). Repeatable."
