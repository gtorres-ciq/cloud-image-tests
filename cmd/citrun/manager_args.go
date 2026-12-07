package main

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var protectedManagerFlags = map[string]bool{
	"project": true, "project_id": true, "images": true, "image": true, "image_family": true, "image_project": true, "images_projects": true,
	"x86_shape": true, "arm64_shape": true, "zones": true, "zone": true, "filter": true, "parallel_count": true, "timeout": true,
	"out_path": true, "custom_startup_script": true, "shapevalidation_test_filter": true, "help": true, "h": true,
	"test_projects": true, "machine_type": true, "zone_override": true, "all_image_families": true, "exclude": true, "exclude_discrete_tests": true,
	"print": true, "validate": true, "compute_endpoint_override": true, "architecture_type": true, "set_exit_status": true, "gcs_path": true, "local_path": true, "write_local_artifacts": true,
	"parallel_stagger": true, "use_reservations": true, "reservation_urls": true, "reservation_bound": true, "accelerator_type": true, "accelerator_count": true, "external_ip": true, "network": true, "subnet": true,
}
var managerFlagName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)

func ValidateManagerArgs(args []string, capabilities map[string]bool) error {
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if !strings.HasPrefix(token, "-") || token == "-" || token == "--" {
			return fmt.Errorf("manager_args: expected an option, got %q", token)
		}
		option := strings.TrimPrefix(strings.TrimPrefix(token, "-"), "-")
		name, value, hasValue := strings.Cut(option, "=")
		if !managerFlagName.MatchString(name) || protectedManagerFlags[name] {
			return fmt.Errorf("manager_args: protected or invalid option %q", name)
		}
		if seen[name] {
			return fmt.Errorf("manager_args: duplicate option %q", name)
		}
		seen[name] = true
		boolean, known := capabilities[name]
		if capabilities != nil && !known {
			return fmt.Errorf("manager does not support -%s", name)
		}
		if known && boolean {
			if hasValue {
				if _, err := strconv.ParseBool(value); err != nil {
					return fmt.Errorf("-%s requires a boolean", name)
				}
			}
			continue
		}
		if hasValue {
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			i++
			continue
		}
		if capabilities != nil {
			return fmt.Errorf("manager_args: -%s requires a value", name)
		}
	}
	return nil
}

var helpFlag = regexp.MustCompile(`(?m)^  -([A-Za-z][A-Za-z0-9_-]*)(?:[ \t]+([^\n]+))?$`)

func ParseManagerHelp(output []byte) (map[string]bool, error) {
	caps := map[string]bool{}
	if !strings.Contains(string(output), "Usage of ") {
		return nil, fmt.Errorf("manager preflight: missing usage header")
	}
	for _, m := range helpFlag.FindAllStringSubmatch(string(output), -1) {
		caps[m[1]] = strings.TrimSpace(m[2]) == ""
	}
	if _, ok := caps["project"]; !ok {
		return nil, fmt.Errorf("manager preflight: incomplete help (project)")
	}
	if _, ok := caps["filter"]; !ok {
		return nil, fmt.Errorf("manager preflight: incomplete help (filter)")
	}
	return caps, nil
}
func ProbeManagerCapabilities(ctx context.Context, image string) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "docker", "run", "--rm", "--network=none", image, "-help").CombinedOutput()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 {
			return nil, fmt.Errorf("manager help preflight: %w", err)
		}
	}
	return ParseManagerHelp(output)
}
