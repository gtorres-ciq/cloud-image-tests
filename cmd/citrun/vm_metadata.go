// vm_metadata.go — -vm_metadata_file key=path flag for citrun.
//
// Repeated flag; each file is bind-mounted read-only into every manager
// container (outside the job dir, so it is never uploaded with the run dir)
// and passed as -vm_metadata_file <key>=<mount path>, which stages the
// content as instance metadata under <key> on every test VM. The
// motivating use: dnf credentials for Pulp content-guarded repositories
// (repo-auth=...), fetched by the guest startup script from the metadata
// server.

package main

import (
	"fmt"
	"strings"

	imagetest "github.com/GoogleCloudPlatform/cloud-image-tests"
)

// vmMetadataFilesFlag collects repeated -vm_metadata_file key=path pairs.
type vmMetadataFilesFlag map[string]string

func (f *vmMetadataFilesFlag) Set(s string) error {
	key, path, ok := strings.Cut(s, "=")
	if !ok {
		return fmt.Errorf("want key=path, got %q", s)
	}
	if err := imagetest.ValidateVMMetadataKey(key); err != nil {
		return err
	}
	if path == "" {
		return fmt.Errorf("-vm_metadata_file %s: empty path", key)
	}
	if *f == nil {
		*f = vmMetadataFilesFlag{}
	}
	(*f)[key] = path
	return nil
}

func (f vmMetadataFilesFlag) String() string {
	return strings.Join(imagetest.SortedVMMetadataKeys(f), ",")
}

const vmMetadataFilesFlagUsage = "key=path file staged onto every test VM as metadata key <key> (e.g. repo-auth=creds for a guest startup script needing authenticated dnf repos). Repeatable."

// requiredRunnerOptions lists manager flags that must be supported by the
// manager container image for this run, used by the v2 preflight probe.
func requiredRunnerOptions(customStartup string, vmMeta vmMetadataFilesFlag, vmScopes vmScopesFlag) []string {
	var req []string
	if customStartup != "" {
		req = append(req, "custom_startup_script")
	}
	if len(vmMeta) > 0 {
		req = append(req, "vm_metadata_file")
	}
	if len(vmScopes) > 0 {
		req = append(req, "vm_scope")
	}
	return req
}
