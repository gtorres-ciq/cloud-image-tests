// Copyright 2026 Google LLC.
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

package packagevalidation

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/GoogleCloudPlatform/cloud-image-tests/utils"
	"github.com/GoogleCloudPlatform/cloud-image-tests/utils/ootgve"
)

func TestOOTGVEModule(t *testing.T) {
	utils.LinuxOnly(t)
	if err := ootgve.CheckModule(utils.Context(t)); err != nil {
		t.Fatal(err)
	}

	for _, field := range []string{"filename", "version"} {
		output, err := exec.CommandContext(utils.Context(t), "modinfo", "-F", field, "gve").CombinedOutput()
		if err != nil {
			t.Fatalf("reading gve module %s: %v; output: %s", field, err, output)
		}
		t.Logf("gve module %s: %s", field, strings.TrimSpace(string(output)))
	}
	for _, field := range []string{"version", "taint"} {
		output, err := os.ReadFile("/sys/module/gve/" + field)
		if err != nil {
			t.Logf("loaded gve %s unavailable: %v", field, err)
			continue
		}
		t.Logf("loaded gve %s: %s", field, strings.TrimSpace(string(output)))
	}
	t.Log("gve out-of-tree flag: O (validated)")
}
