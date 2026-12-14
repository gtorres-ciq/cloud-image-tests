// vm_scope_flag.go — -vm_scope flag for the manager.
//
// Repeated flag; each listed OAuth access scope is appended to every test
// VM (see imagetest.TestWorkflowOpts.VMScopes in testworkflow.go).
// Validation lives in the root package so the runner and the manager agree
// on the rules.

package main

import (
	"flag"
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

// vmScopesUsage documents the flag for flag.Var.
const vmScopesUsage = "OAuth access scope appended to every test VM (e.g. https://www.googleapis.com/auth/cloud-platform so a guest startup script can call Secret Manager with the instance identity). Repeatable."

func init() {
	// Registered in init: flag.Var returns no value, unlike the flag.String
	// initializers in main.go's var block.
	flag.Var(&vmScopes, "vm_scope", vmScopesUsage)
}
