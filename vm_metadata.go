// vm_metadata.go — staging arbitrary files as VM metadata.
//
// The citrun runner and the manager both accept key=path pairs
// (-vm_metadata_file). The file's content is set verbatim as instance
// metadata under <key> on every test VM, where the guest startup script can
// fetch it from the metadata server. The motivating use: dnf credentials for
// Pulp content-guarded repositories (repo-auth=...), which must never live in
// a repository or a container image.

package imagetest

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// vmMetadataKeyPattern constrains staged metadata keys to names that are safe
// as metadata attributes and as file names inside the job directory.
var vmMetadataKeyPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// vmMetadataReservedKeys are set by the framework or the guest environment;
// user-provided files must not collide with them.
var vmMetadataReservedKeys = map[string]bool{
	"startup-script":                true, // guest agent: Linux startup script
	"startup-script-url":            true, // guest agent: startup script URL
	"shutdown-script":               true, // guest agent: shutdown script
	"shutdown-script-url":           true, // guest agent: shutdown script URL
	"windows-startup-script-ps1":    true, // guest agent: Windows startup script
	"windows-shutdown-script-ps1":   true, // guest agent: Windows shutdown script
	"windows-shutdown-script-url":   true, // guest agent: Windows shutdown URL
	"sysprep-specialize-script-url": true, // guest agent: Windows sysprep script
	"ssh-keys":                      true, // guest agent: SSH keys
	"google-logging-enabled":        true, // set by the pipelines
	"user-data":                     true, // guest agent: user data
}

// ValidateVMMetadataKey checks that key is usable as a staged metadata key.
func ValidateVMMetadataKey(key string) error {
	if !vmMetadataKeyPattern.MatchString(key) {
		return fmt.Errorf("metadata key %q must match %s", key, vmMetadataKeyPattern.String())
	}
	if vmMetadataReservedKeys[key] {
		return fmt.Errorf("metadata key %q is reserved by the framework", key)
	}
	if strings.HasPrefix(key, "_test_") {
		return fmt.Errorf("metadata keys with prefix _test_ are reserved by the framework")
	}
	return nil
}

// LoadVMMetadataFiles reads each key=path pair and returns key -> file
// content. Contents are never logged; only keys are.
func LoadVMMetadataFiles(files map[string]string) (map[string]string, error) {
	md := make(map[string]string, len(files))
	for key, path := range files {
		if err := ValidateVMMetadataKey(key); err != nil {
			return nil, err
		}
		if path == "" {
			return nil, fmt.Errorf("VM metadata file for key %q: empty path", key)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("VM metadata file for key %q: %v", key, err)
		}
		if len(content) == 0 {
			return nil, fmt.Errorf("VM metadata file for key %q is empty", key)
		}
		md[key] = string(content)
	}
	return md, nil
}

// SortedVMMetadataKeys returns the keys of md sorted, for deterministic
// logging and argument construction.
func SortedVMMetadataKeys(md map[string]string) []string {
	keys := make([]string, 0, len(md))
	for k := range md {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
