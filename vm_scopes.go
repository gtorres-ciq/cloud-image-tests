// vm_scopes.go — extra access scopes for test VMs.
//
// The citrun runner and the manager both accept repeated -vm_scope flags.
// The listed OAuth scopes are appended to every test VM's access scopes,
// alongside the storage scope the framework always adds. The motivating
// use: https://www.googleapis.com/auth/cloud-platform so the guest startup
// script can fetch a Secret Manager secret with the instance's own
// credentials. Validation lives in the root package so the runner and the
// manager agree on the rules.

package imagetest

import (
	"fmt"
	"strings"
)

// vmScopePrefix is the only accepted scope URL prefix: GCE access scopes are
// always Google OAuth scope URLs, and constraining the prefix keeps the flag
// from smuggling arbitrary strings into the instance API request.
const vmScopePrefix = "https://www.googleapis.com/auth/"

// ValidateVMScope checks that scope is a valid GCE access scope URL.
func ValidateVMScope(scope string) error {
	if !strings.HasPrefix(scope, vmScopePrefix) {
		return fmt.Errorf("access scope %q must start with %s", scope, vmScopePrefix)
	}
	name := strings.TrimPrefix(scope, vmScopePrefix)
	if name == "" || strings.ContainsAny(scope, " \t") {
		return fmt.Errorf("access scope %q must name a non-empty scope without whitespace", scope)
	}
	return nil
}
