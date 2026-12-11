// vm_metadata_flag.go — -vm_metadata_file key=path flag for the manager.
//
// Repeated flag; each pair's file content is staged as instance metadata
// under <key> on every test VM (see imagetest.VMMetadataFiles in
// testworkflow.go). Validation lives in the root package so the runner and
// the manager agree on the rules.

package main

import (
	"flag"
	"fmt"
	"strings"

	imagetest "github.com/GoogleCloudPlatform/cloud-image-tests"
)

// vmMetadataFileFlag collects repeated -vm_metadata_file key=path pairs.
type vmMetadataFileFlag map[string]string

func (f *vmMetadataFileFlag) Set(s string) error {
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
		*f = vmMetadataFileFlag{}
	}
	(*f)[key] = path
	return nil
}

func (f vmMetadataFileFlag) String() string {
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	return strings.Join(keys, ",")
}

// vmMetadataFilesUsage documents the flag for flag.Var.
const vmMetadataFilesUsage = "key=path file whose content is set as metadata key <key> on every test VM (e.g. repo-auth=creds consumed by the guest startup script for authenticated dnf repos). Repeatable."

func init() {
	// Registered in init: flag.Var returns no value, unlike the flag.String
	// initializers in main.go's var block.
	flag.Var(&vmMetadataFiles, "vm_metadata_file", vmMetadataFilesUsage)
}
