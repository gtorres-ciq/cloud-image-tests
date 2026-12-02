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

// Package nvidiasmoke checks the NVIDIA drivers shipped in an image and records
// evidence consumed by citrun's kmod report. It never installs drivers.
package nvidiasmoke

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
)

const EvidencePrefix = "NVIDIA_KMOD_EVIDENCE "

type Module struct {
	Name string `json:"name"`
	Path string `json:"path"
"strconv"`
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Loaded    string `json:"loaded"`
}

type Evidence struct {
	Image      string    `json:"image"`
	CapturedAt time.Time `json:"captured_at"`
	Kernel     string    `json:"kernel"`
	GPU        string    `json:"gpu"`
	Driver     string    `json:"driver"`
	Modules    []Module  `json:"modules"`
	Error      string    `json:"error,omitempty"`
}

type Runner func(name string, args ...string) (string, error)

// Check attempts every observation even after a command fails so failed tests
// still retain useful package and kernel provenance.
func Check(image string, run Runner) (Evidence, error) {
	e := Evidence{Image: image, CapturedAt: time.Now().UTC()}
	var failures []error
	query := func(name string, args ...string) string {
		out, err := run(name, args...)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s %s: %w; output: %s", name, strings.Join(args, " "), err, out))
			return ""
		}
		return strings.TrimSpace(out)
	}
	e.Kernel = query("uname", "-r")
	for _, name := range []string{"nvidia", "nvidia_uvm"} {
		query("modprobe", name)
		m := Module{Name: name}
		m.Path = query("modinfo", "-F", "filename", name)
		if m.Path != "" {
			m.Path = query("readlink", "-f", m.Path)
		}
		if m.Path != "" {
			m.Package = query("rpm", "-qf", "--qf", "%{NAME}-%{EPOCHNUM}:%{VERSION}-%{RELEASE}.%{ARCH}", m.Path)
		}
		m.Installed = query("modinfo", "-F", "version", name)
		m.Loaded = query("cat", "/sys/module/"+name+"/version")
		if m.Path == "" || !strings.HasPrefix(m.Package, "kmod-nvidia-") || m.Installed == "" || m.Loaded != m.Installed {
			failures = append(failures, fmt.Errorf("module %s: missing kmod provenance or installed/loaded version mismatch: %+v", name, m))
		}
		e.Modules = append(e.Modules, m)
	}
	gpu := query("nvidia-smi", "--query-gpu=name,driver_version", "--format=csv,noheader,nounits")
	rows := strings.Split(gpu, "\n")
	if len(rows) != 1 || len(strings.Split(rows[0], ",")) != 2 {
		failures = append(failures, fmt.Errorf("expected exactly one GPU, got %q", gpu))
	} else {
		fields := strings.Split(rows[0], ",")
		e.GPU = strings.TrimSpace(fields[0])
		e.Driver = strings.TrimSpace(fields[1])
		if e.GPU == "" || e.Driver == "" || e.Driver != e.Modules[0].Loaded {
			failures = append(failures, fmt.Errorf("GPU driver %q does not match loaded module %q", e.Driver, e.Modules[0].Loaded))
		}
	}
	for _, m := range e.Modules {
		if m.Loaded != "" && m.Loaded != e.Driver {
			failures = append(failures, fmt.Errorf("module %s loaded version %q does not match GPU driver %q", m.Name, m.Loaded, e.Driver))
		}
	}
	branch, parseErr := strconv.Atoi(strings.Split(e.Driver, ".")[0])
	if parseErr != nil || branch < 580 {
		failures = append(failures, fmt.Errorf("driver %q must be branch 580 or newer", e.Driver))
	}
	if strings.Contains(path.Base(image), "-nvidia-580") && !strings.HasPrefix(e.Driver, "580.") {
		failures = append(failures, fmt.Errorf("580 image has driver %q, want 580.x", e.Driver))
	}
	if e.Kernel == "" {
		failures = append(failures, errors.New("missing running kernel release"))
	}
	err := errors.Join(failures...)
	if err != nil {
		e.Error = err.Error()
	}
	return e, err
}
