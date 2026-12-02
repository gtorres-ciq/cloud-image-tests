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
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/GoogleCloudPlatform/cloud-image-tests/utils"
	smoke "github.com/GoogleCloudPlatform/cloud-image-tests/utils/nvidiasmoke"
)

func TestNVIDIAKmods(t *testing.T) {
	utils.LinuxOnly(t)
	ctx := utils.Context(t)
	image, err := utils.GetMetadata(ctx, "instance", "image")
	if err != nil {
		t.Fatal(err)
	}
	if !supportedImage(image[strings.LastIndex(image, "/")+1:]) {
		t.Fatalf("unsupported image %q", image)
	}
	evidence, checkErr := smoke.Check(image, func(name string, args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		return string(out), err
	})
	raw, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s%s", smoke.EvidencePrefix, raw)
	if checkErr != nil {
		t.Fatal(checkErr)
	}
}
