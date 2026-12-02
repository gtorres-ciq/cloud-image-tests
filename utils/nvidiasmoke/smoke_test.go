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

import (
	"fmt"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		name, fail, version, gpu, image string
		wantErr                         bool
	}{
		{name: "healthy", version: "580.105.08", gpu: "NVIDIA L4, 580.105.08"},
		{name: "modprobe failure", fail: "modprobe nvidia", version: "580.105.08", gpu: "NVIDIA L4, 580.105.08", wantErr: true},
		{name: "stale module", version: "570.1", gpu: "NVIDIA L4, 580.105.08", wantErr: true},
		{name: "no gpu", version: "580.105.08", wantErr: true},
		{name: "two gpus", version: "580.105.08", gpu: "NVIDIA L4, 580.105.08\nNVIDIA L4, 580.105.08", wantErr: true},
		{name: "fixed branch", version: "590.1", gpu: "NVIDIA L4, 590.1", image: "rocky-linux-9-optimized-gcp-nvidia-580-v20261202", wantErr: true},
		{name: "latest rejects old branch", version: "570.1", gpu: "NVIDIA L4, 570.1", image: "rocky-linux-9-optimized-gcp-nvidia-latest-v20261202", wantErr: true},
		{name: "latest advances", version: "590.1", gpu: "NVIDIA L4, 590.1", image: "rocky-linux-9-optimized-gcp-nvidia-latest-v20261202"},
		{name: "uvm version mismatch", version: "580.105.08", gpu: "NVIDIA L4, 580.105.08", wantErr: true},
		{name: "wrong rpm owner", version: "580.105.08", gpu: "NVIDIA L4, 580.105.08", wantErr: true},
		{name: "missing loaded module", fail: "cat /sys/module/nvidia_uvm/version", version: "580.105.08", gpu: "NVIDIA L4, 580.105.08", wantErr: true},
		{name: "smi failure", fail: "nvidia-smi", version: "580.105.08", wantErr: true},
		{name: "rpm failure", fail: "rpm -qf", version: "580.105.08", gpu: "NVIDIA L4, 580.105.08", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			image := tc.image
			if image == "" {
				image = "rocky-linux-9-optimized-gcp-nvidia-580-v20261202"
			}
			run := func(name string, args ...string) (string, error) {
				key := name + " " + strings.Join(args, " ")
				if tc.name == "uvm version mismatch" && (key == "modinfo -F version nvidia_uvm" || key == "cat /sys/module/nvidia_uvm/version") {
					return "580.99.01", nil
				}
				if tc.name == "wrong rpm owner" && name == "rpm" {
					return "kernel-modules-6.12.0.x86_64", nil
				}
				if tc.fail != "" && strings.HasPrefix(key, tc.fail) {
					return "failure output", fmt.Errorf("command failed")
				}
				switch name {
				case "uname":
					return "6.12.0", nil
				case "modprobe":
					return "", nil
				case "modinfo":
					if args[1] == "filename" {
						return "/lib/modules/6.12.0/extra/nvidia.ko", nil
					}
					return tc.version, nil
				case "readlink":
					return args[len(args)-1], nil
				case "rpm":
					return "kmod-nvidia-dc-open580-580.105.08-1.el9.x86_64", nil
				case "cat":
					return "580.105.08", nil
				case "nvidia-smi":
					return tc.gpu, nil
				}
				return "", fmt.Errorf("unexpected command %s", key)
			}
			// Match installed/loaded versions for the latest-branch advancement case.
			wrapped := func(name string, args ...string) (string, error) {
				if name == "cat" && tc.name != "stale module" && tc.name != "uvm version mismatch" && tc.fail == "" {
					return tc.version, nil
				}
				return run(name, args...)
			}
			e, err := Check(image, wrapped)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Check error=%v, wantErr=%v", err, tc.wantErr)
			}
			if e.Kernel != "6.12.0" || len(e.Modules) != 2 {
				t.Fatalf("partial evidence lost: %+v", e)
			}
			if tc.fail != "" && !strings.Contains(e.Error, "failure output") {
				t.Fatalf("missing command diagnostics: %+v", e)
			}
		})
	}
}
