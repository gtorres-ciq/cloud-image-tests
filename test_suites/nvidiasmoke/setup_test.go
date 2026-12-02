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

package nvidiasmoke

import "testing"

func TestImageGate(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"rocky-linux-8-optimized-gcp-nvidia-580-v20261202", true},
		{"rocky-linux-10-optimized-gcp-nvidia-latest", true},
		{"rocky-linux-9-optimized-gcp-nvidia-580-arm64", false},
		{"custom-rocky-linux-9-optimized-gcp-nvidia-580", false},
		{"rocky-linux-9-optimized-gcp", false},
		{"ubuntu-accelerator-2404-amd64-with-nvidia-570", false},
	} {
		if got := supportedImage(tc.name); got != tc.want {
			t.Errorf("supportedImage(%q)=%v", tc.name, got)
		}
	}
	if err := validateShape("n1-standard-4"); err == nil {
		t.Fatal("accepted a machine without an attached GPU")
	}
	if err := validateShape("g2-standard-4"); err != nil {
		t.Fatal(err)
	}
}

func TestGPUProvisioning(t *testing.T) {
	instance, disks := vmConfig("g2-standard-4")
	if instance.MachineType != "g2-standard-4" || instance.Scheduling == nil || instance.Scheduling.OnHostMaintenance != "TERMINATE" {
		t.Fatalf("invalid GPU instance config: %+v", instance)
	}
	if len(disks) != 1 || disks[0].Type != "pd-balanced" || disks[0].Name == "" {
		t.Fatalf("G2 requires a supported boot disk, got %+v", disks)
	}
	if len(instance.GuestAccelerators) != 0 {
		t.Fatalf("G2 must use its built-in GPU: %+v", instance.GuestAccelerators)
	}
}
