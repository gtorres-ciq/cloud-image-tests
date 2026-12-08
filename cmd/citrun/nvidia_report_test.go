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

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	smoke "github.com/GoogleCloudPlatform/cloud-image-tests/utils/nvidiasmoke"
)

func TestNVIDIASummary(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name      string
		status    JobStatus
		evidence  bool
		stale     bool
		malformed bool
		skipped   bool
		noAttempt bool
	}{
		{name: "passed", status: StatusPassed, evidence: true},
		{name: "failed evidence", status: StatusFailedReal, evidence: true},
		{name: "provisioning failure", status: StatusFailedInfra},
		{name: "quarantine", status: StatusQuarantined},
		{name: "skipped guest", status: StatusFailedReal, evidence: true, skipped: true},
		{name: "no attempt", status: StatusPassed, evidence: true, noAttempt: true},
		{name: "stale", status: StatusFailedInfra, evidence: true, stale: true},
		{name: "malformed", status: StatusPassed, malformed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			st := NewRunState("r", now, []Job{{ID: "gpu", Suite: "nvidiasmoke", BaseImage: "rocky-nvidia-580", Shape: "g2-standard-4"}})
			rec := st.Jobs["gpu"]
			rec.Status = tc.status
			rec.Attempts = []Attempt{{Start: now, Result: ClassPass}}
			if tc.noAttempt {
				rec.Attempts = nil
			}
			if tc.status == StatusFailedInfra {
				rec.Attempts[0].Result = ClassStockout
			}
			os.MkdirAll(filepath.Join(dir, "jobs", "gpu"), 0755)
			if tc.evidence || tc.malformed {
				when := now.Add(time.Second)
				if tc.stale {
					when = now.Add(-time.Hour)
				}
				e := smoke.Evidence{CapturedAt: when, Image: "resolved-image-v20261202", Kernel: "6.12.0", GPU: "NVIDIA L4", Driver: "580.105.08", Modules: []smoke.Module{{Name: "nvidia", Path: "/extra/nvidia.ko", Package: "kmod-nvidia-dc-open580-580.105.08-1.x86_64", Installed: "580.105.08", Loaded: "580.105.08"}}}
				raw, _ := json.Marshal(e)
				if tc.malformed {
					raw = []byte("{broken}")
				}
				xml := fmt.Sprintf(`<testsuites><testsuite><testcase name="TestNVIDIAKmods"><system-out><![CDATA[    smoke_test.go:40: %s%s
]]></system-out></testcase></testsuite></testsuites>`, smoke.EvidencePrefix, raw)
				if tc.skipped {
					xml = strings.Replace(xml, "<system-out>", "<skipped/><system-out>", 1)
				}
				os.WriteFile(filepath.Join(dir, "jobs", "gpu", "junit.xml"), []byte(xml), 0644)
			}
			if err := writeReportFiles(dir, st, 5); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "nvidia-kmod-summary.md"))
			if err != nil {
				t.Fatal(err)
			}
			out := string(raw)
			inline, _ := BuildReport(st, dir, 5)
			if !strings.Contains(inline, "## NVIDIA smoke coverage") || !strings.Contains(inline, "rocky-nvidia-580") {
				t.Errorf("missing inline NVIDIA coverage: %s", inline)
			}
			valid := tc.evidence && !tc.stale && !tc.skipped && !tc.noAttempt
			if valid && !strings.Contains(inline, "580.105.08") {
				t.Error("inline table omitted observed versions")
			}
			if !valid && strings.Contains(inline, "580.105.08") {
				t.Error("inline table leaked invalid evidence")
			}
			if valid && !strings.Contains(inline, "match") {
				t.Error("inline table omitted version comparison")
			}
			for _, want := range []string{"rocky-nvidia-580", "g2-standard-4", string(tc.status)} {
				if !strings.Contains(out, want) {
					t.Errorf("missing %s: %s", want, out)
				}
			}
			if tc.evidence && !tc.stale && !tc.skipped && !tc.noAttempt {
				for _, want := range []string{"6.12.0", "resolved-image-v20261202", "580.105.08", "kmod-nvidia", "jobs/gpu/junit.xml"} {
					if !strings.Contains(out, want) {
						t.Errorf("missing %s: %s", want, out)
					}
				}
			} else {
				if !strings.Contains(out, "missing evidence") {
					t.Errorf("missing absence warning: %s", out)
				}
				if strings.Contains(out, "580.105.08") {
					t.Errorf("stale evidence leaked: %s", out)
				}
			}
		})
	}
}

func TestNVIDIAOverviewPartialAndMismatchedVersions(t *testing.T) {
	for _, tc := range []struct {
		name, installed, loaded, driver string
		want                            string
		complete                        bool
	}{
		{"partial module evidence", "580.1", "580.1", "580.1", "0 with confirmed", false},
		{"complete evidence", "580.1", "580.1", "580.1", "1 with confirmed", true},
		{"mismatch", "580.1", "580.2", "580.1", "MISMATCH", false},
		{"missing installed", "", "580.1", "580.1", "unknown", false},
		{"missing driver", "580.1", "580.1", "", "unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			dir := t.TempDir()
			st := NewRunState("r", now, []Job{{ID: "gpu", Suite: "nvidiasmoke", BaseImage: "image", Shape: "g2-standard-4"}})
			st.Jobs["gpu"].Status = StatusPassed
			st.Jobs["gpu"].Attempts = []Attempt{{Start: now, Result: ClassPass}}
			e := smoke.Evidence{CapturedAt: now.Add(time.Second), Image: "image-v1", Kernel: "kernel", GPU: "L4", Driver: tc.driver, Modules: []smoke.Module{{Name: "nvidia", Installed: tc.installed, Loaded: tc.loaded}}}
			if tc.complete {
				e.Modules[0].Path = "/extra/nvidia.ko"
				e.Modules[0].Package = "kmod-nvidia-test"
				e.Modules = append(e.Modules, smoke.Module{Name: "nvidia_uvm", Path: "/extra/nvidia_uvm.ko", Package: "kmod-nvidia-test", Installed: tc.installed, Loaded: tc.loaded})
			}
			raw, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			d := filepath.Join(dir, "jobs", "gpu")
			if err := os.MkdirAll(d, 0755); err != nil {
				t.Fatal(err)
			}
			xml := fmt.Sprintf(`<testsuites><testsuite><testcase name="TestNVIDIAKmods"><system-out><![CDATA[%s%s]]></system-out></testcase></testsuite></testsuites>`, smoke.EvidencePrefix, raw)
			if err := os.WriteFile(filepath.Join(d, "junit.xml"), []byte(xml), 0600); err != nil {
				t.Fatal(err)
			}
			md, _ := BuildReport(st, dir, 5)
			if !strings.Contains(md, tc.want) {
				t.Fatal(md)
			}
		})
	}
}
