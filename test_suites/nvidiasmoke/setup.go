// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package nvidiasmoke verifies optimized NVIDIA images on a single L4 GPU.
package nvidiasmoke

import (
	"fmt"
	"regexp"

	imagetest "github.com/GoogleCloudPlatform/cloud-image-tests"
	daisy "github.com/GoogleCloudPlatform/compute-daisy"
	"google.golang.org/api/compute/v1"
)

var Name = "nvidiasmoke"
var imagePattern = regexp.MustCompile(`^rocky-linux-(8|9|10)-optimized-gcp-nvidia-(580|latest)(-v[0-9]+)?$`)

func supportedImage(name string) bool { return imagePattern.MatchString(name) }
func validateShape(name string) error {
	if name != "g2-standard-4" {
		return fmt.Errorf("nvidiasmoke requires g2-standard-4 with one L4 GPU, got %q", name)
	}
	return nil
}

func TestSetup(t *imagetest.TestWorkflow) error {
	if !supportedImage(t.Image.Name) {
		t.Skip("nvidiasmoke only supports x86 Rocky optimized NVIDIA 580/latest images")
		return nil
	}
	if err := validateShape(t.MachineType.Name); err != nil {
		return err
	}
	instance, disks := vmConfig(t.MachineType.Name)
	vm, err := t.CreateTestVMFromInstance(instance, disks)
	if err != nil {
		return err
	}
	vm.RunTests("^TestNVIDIAKmods$")
	return nil
}

// G2 has a built-in GPU and requires a supported disk type rather than the
// framework's default for unrecognized machine families. Maintenance cannot live-migrate a GPU VM.
func vmConfig(machineType string) (*daisy.Instance, []*compute.Disk) {
	return &daisy.Instance{Instance: compute.Instance{
		Name: "nvidiasmoke", MachineType: machineType,
		Scheduling: &compute.Scheduling{OnHostMaintenance: "TERMINATE"},
	}}, []*compute.Disk{{Name: "nvidiasmoke", Type: "pd-balanced"}}
}
