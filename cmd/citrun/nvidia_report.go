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
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	smoke "github.com/GoogleCloudPlatform/cloud-image-tests/utils/nvidiasmoke"
)

// nvidiaEvidence reads only the current guest test's structured output. Evidence
// predating the latest attempt is never presented as a tested kmod version.
func nvidiaEvidence(runDir, id string, rec *JobRecord) *smoke.Evidence {
	if len(rec.Attempts) == 0 || rec.Status == StatusQueued || rec.Status == StatusRunning || rec.Status == StatusQuarantined {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(runDir, "jobs", id, "junit.xml"))
	if err != nil {
		return nil
	}
	var doc struct {
		Suites []struct {
			Cases []struct {
				Name    string    `xml:"name,attr"`
				Output  string    `xml:"system-out"`
				Skipped *struct{} `xml:"skipped"`
			} `xml:"testcase"`
		} `xml:"testsuite"`
	}
	if xml.Unmarshal(raw, &doc) != nil {
		return nil
	}
	for _, s := range doc.Suites {
		for _, tc := range s.Cases {
			if tc.Name != "TestNVIDIAKmods" || tc.Skipped != nil {
				continue
			}
			for _, line := range strings.Split(tc.Output, "\n") {
				i := strings.Index(line, smoke.EvidencePrefix)
				if i < 0 {
					continue
				}
				var e smoke.Evidence
				if json.Unmarshal([]byte(line[i+len(smoke.EvidencePrefix):]), &e) != nil || e.CapturedAt.IsZero() || e.CapturedAt.Before(rec.Attempts[len(rec.Attempts)-1].Start) {
					continue
				}
				return &e
			}
		}
	}
	return nil
}

func markdownCell(s string) string {
	if s == "" {
		return "unknown"
	}
	return strings.NewReplacer("|", "&#124;", "\n", "<br>", "\r", "", "<", "&lt;", ">", "&gt;").Replace(s)
}

func buildNVIDIASummary(st *RunState, runDir string) string {
	var b strings.Builder
	fmt.Fprint(&b, "# NVIDIA kmod smoke summary\n\nVersions below are guest observations from the latest attempt. A job outcome of passed is required to claim successful smoke coverage. Missing evidence does not establish that any kmod was tested.\n")
	fmt.Fprintln(&b, "| Image family | Resolved image | Shape | Kernel | GPU / driver | Module | Module path | RPM NEVRA | Installed version | Loaded version | Job outcome | Evidence |")
	fmt.Fprintln(&b, "|---|---|---|---|---|---|---|---|---|---|---|---|")
	count := 0
	for _, id := range st.Order {
		rec := st.Jobs[id]
		if rec.Job.Suite != "nvidiasmoke" {
			continue
		}
		count++
		e := nvidiaEvidence(runDir, id, rec)
		outcome := string(rec.Status)
		if len(rec.Attempts) > 0 {
			a := rec.Attempts[len(rec.Attempts)-1]
			if a.Detail != "" {
				outcome += "; " + a.Detail
			}
		}
		if e == nil {
			fmt.Fprintf(&b, "| %s | unknown | %s | unknown | unknown | unknown | unknown | unknown | unknown | unknown | %s | missing evidence; [job log](jobs/%s/job.log) |\n", markdownCell(rec.Job.BaseImage), markdownCell(rec.Job.Shape), markdownCell(outcome), id)
			continue
		}
		if e.Error != "" {
			outcome += "; " + e.Error
		}
		modules := e.Modules
		if len(modules) == 0 {
			modules = []smoke.Module{{}}
			outcome += "; partial evidence"
		}
		for _, m := range modules {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s / %s | %s | %s | %s | %s | %s | %s | [JUnit](jobs/%s/junit.xml) |\n", markdownCell(rec.Job.BaseImage), markdownCell(e.Image), markdownCell(rec.Job.Shape), markdownCell(e.Kernel), markdownCell(e.GPU), markdownCell(e.Driver), markdownCell(m.Name), markdownCell(m.Path), markdownCell(m.Package), markdownCell(m.Installed), markdownCell(m.Loaded), markdownCell(outcome), id)
		}
	}
	if count == 0 {
		fmt.Fprintln(&b, "\nNo NVIDIA smoke jobs were selected for this run.")
	}
	return b.String()
}

// writeNVIDIAOverview keeps the console useful without expanding every module's
// package/path details. It shares the latest-attempt evidence rules with the
// detailed artifact and never infers tested versions from the image name.
func writeNVIDIAOverview(b *strings.Builder, st *RunState, runDir string) {
	var jobs []*JobRecord
	passed, blocked, confirmed := 0, 0, 0
	for _, id := range st.Order {
		rec := st.Jobs[id]
		if rec.Job.Suite != "nvidiasmoke" {
			continue
		}
		jobs = append(jobs, rec)
		e := nvidiaEvidence(runDir, id, rec)
		if rec.Status == StatusPassed {
			passed++
		}
		if rec.Status == StatusFailedInfra && e == nil {
			blocked++
		}
		if rec.Status == StatusPassed && e != nil && nvidiaEvidenceComplete(e) && nvidiaVersionMatch(e) == "match" {
			confirmed++
		}
	}
	fmt.Fprint(b, "## NVIDIA smoke coverage\n\n")
	if len(jobs) == 0 {
		fmt.Fprint(b, "No NVIDIA smoke jobs selected.\n\n")
		return
	}
	fmt.Fprintf(b, "%d selected; %d passed jobs; %d blocked with no current guest evidence; %d with confirmed version matches and successful smoke coverage.\n\n", len(jobs), passed, blocked, confirmed)
	fmt.Fprint(b, "| Job | Kernel | GPU / driver | Module: installed -> loaded | Version check | Outcome |\n|---|---|---|---|---|---|\n")
	for _, rec := range jobs {
		e := nvidiaEvidence(runDir, rec.Job.ID, rec)
		outcome := string(rec.Status)
		if e == nil {
			if rec.Status == StatusFailedInfra && len(rec.Attempts) > 0 {
				outcome += " / " + rec.Attempts[len(rec.Attempts)-1].Result
			}
			fmt.Fprintf(b, "| %s | unknown | unknown | unknown | missing evidence | %s |\n", jobLink(rec.Job), markdownCell(outcome))
			continue
		}
		var versions []string
		for _, m := range e.Modules {
			versions = append(versions, markdownCell(m.Name)+": "+markdownCell(m.Installed)+" → "+markdownCell(m.Loaded))
		}
		if len(versions) == 0 {
			versions = append(versions, "unknown")
		}
		if e.Error != "" {
			outcome += " / " + e.Error
		}
		fmt.Fprintf(b, "| %s | %s | %s / %s | %s | %s | %s |\n", jobLink(rec.Job), markdownCell(e.Kernel), markdownCell(e.GPU), markdownCell(e.Driver), strings.Join(versions, "<br>"), nvidiaVersionMatch(e), markdownCell(outcome))
	}
	fmt.Fprint(b, "\n[NVIDIA module packages, paths, resolved images and JUnit evidence](nvidia-kmod-summary.md)\n\n")
}

func nvidiaVersionMatch(e *smoke.Evidence) string {
	if len(e.Modules) == 0 {
		return "unknown"
	}
	missing := e.Driver == ""
	for _, m := range e.Modules {
		if m.Installed == "" || m.Loaded == "" {
			missing = true
			continue
		}
		if m.Installed != m.Loaded || (e.Driver != "" && m.Loaded != e.Driver) {
			return "MISMATCH"
		}
	}
	if missing {
		return "unknown"
	}
	return "match"
}

// A successful job with partial observations still does not establish complete
// smoke coverage. Both modules checked by the guest must have provenance.
func nvidiaEvidenceComplete(e *smoke.Evidence) bool {
	if e.Error != "" || e.Image == "" || e.Kernel == "" || e.GPU == "" {
		return false
	}
	seen := map[string]bool{}
	for _, m := range e.Modules {
		if m.Path != "" && strings.HasPrefix(m.Package, "kmod-nvidia-") {
			seen[m.Name] = true
		}
	}
	return seen["nvidia"] && seen["nvidia_uvm"]
}
