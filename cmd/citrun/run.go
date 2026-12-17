// cmd/citrun/run.go
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

func splitGlobs(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	configPath := fs.String("config", "citrun.yaml", "config file")
	configs := fs.String("configs", "", "comma-separated config name globs")
	images := fs.String("images", "", "comma-separated image globs")
	shapes := fs.String("shapes", "", "comma-separated shape globs")
	suites := fs.String("suites", "", "comma-separated suite globs")
	runDir := fs.String("run-dir", "", "run directory (default runs/<timestamp>)")
	dryRun := fs.Bool("dry-run", false, "print the expanded plan and exit")
	tier := fs.String("tier", "all", "matrix slice: all (default), or a tier name from citrun.yaml tiers: (1=mandate, 2=flag-only)")
	customStartup := fs.String("custom_startup_script", "", "path to a startup script run on each test VM before its tests (copied into every job dir)")
	var vmMetadata vmMetadataFilesFlag
	fs.Var(&vmMetadata, "vm_metadata_file", vmMetadataFilesFlagUsage)
	var vmScopes vmScopesFlag
	fs.Var(&vmScopes, "vm_scope", vmScopesFlagUsage)
	var rotation rotationOverride
	fs.Var(&rotation, "rotation-index", "override v2 weekly rotation index (signed integer)")
	fs.Parse(args)

	planCreatedAt := time.Now()
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		log.Print(err)
		return 3
	}
	if rotation.Provided && cfg.SchemaVersion != 2 {
		log.Print("rotation-index requires schema_version 2")
		return 3
	}
	if *tier != "all" && *tier != "" {
		if _, ok := cfg.Tiers[*tier]; !ok {
			var names []string
			for n := range cfg.Tiers {
				names = append(names, n)
			}
			sort.Strings(names)
			log.Printf("unknown tier %q (configured tiers: %s)", *tier, strings.Join(names, ", "))
			return 3
		}
	}
	filter := JobFilter{Configs: splitGlobs(*configs), Images: splitGlobs(*images),
		Shapes: splitGlobs(*shapes), Suites: splitGlobs(*suites)}
	if *tier != "all" {
		filter.Tier = *tier
	}
	if cfg.SchemaVersion == 2 {
		epoch, _ := time.Parse("2006-01-02", cfg.V2.Rotation.Epoch)
		week := WeekIndex(planCreatedAt, epoch)
		if rotation.Provided {
			week = rotation.Value
		}
		filter.RotationIndex = &week
	}
	jobs, err := ExpandJobs(cfg, filter)
	if err != nil {
		log.Print(err)
		return 3
	}
	if err := validatePlaceable(cfg, jobs); err != nil {
		log.Print(err)
		return 3
	}
	fullJobCount := len(jobs)
	partial := len(filter.Configs)+len(filter.Images)+len(filter.Shapes)+len(filter.Suites) > 0 || (filter.Tier != "" && filter.Tier != "all")
	if cfg.SchemaVersion == 2 {
		full, err := ExpandV2(cfg, JobFilter{}, *filter.RotationIndex)
		if err != nil {
			log.Print(err)
			return 3
		}
		fullJobCount = len(full)
		log.Printf("v2 rotation_index=%d selected=%d/%d partial=%t", *filter.RotationIndex, len(jobs), fullJobCount, partial)
		if len(jobs) == 0 && !(*dryRun) {
			log.Print("No jobs match the selected filters/weekly sample. No assignments were rebalanced; no run was created.")
			return 0
		}
	}
	if *dryRun {
		if cfg.SchemaVersion == 2 {
			partial := len(filter.Configs)+len(filter.Images)+len(filter.Shapes)+len(filter.Suites) > 0 || (filter.Tier != "" && filter.Tier != "all")
			if err := WriteV2Plan(os.Stdout, jobs, *filter.RotationIndex, partial); err != nil {
				log.Print(err)
				return 3
			}
		}
		printPlan(jobs)
		return 0
	}

	dir := *runDir
	if dir == "" {
		dir = filepath.Join("runs", time.Now().Format("20060102-150405"))
	}
	if err := runDirFresh(dir); err != nil {
		log.Print(err)
		return 3
	}
	if cfg.SchemaVersion == 2 {
		jobs, err = PrepareV2(context.Background(), cfg.DockerImage, jobs, ProbeManagerCapabilities, &googleImageResolver{}, requiredRunnerOptions(*customStartup, vmMetadata, vmScopes)...)
		if err != nil {
			log.Printf("v2 preflight: %v", err)
			return 3
		}
	}

	if err := os.MkdirAll(filepath.Join(dir, "jobs"), 0o755); err != nil {
		log.Print(err)
		return 3
	}
	raw := cfg.SourceYAML
	if cfg.SchemaVersion != 2 {
		raw, err = os.ReadFile(*configPath)
	}
	if err != nil {
		log.Print(err)
		return 3
	}
	if err := os.WriteFile(filepath.Join(dir, "citrun.yaml"), raw, 0o644); err != nil {
		log.Print(err)
		return 3
	}

	runID := filepath.Base(dir)
	startedAt := time.Now()
	if cfg.SchemaVersion == 2 {
		startedAt = planCreatedAt
	}
	st := NewRunState(runID, startedAt, jobs)
	if cfg.SchemaVersion == 2 {
		st.Plan = &PlanMetadata{SchemaVersion: 2, RotationIndex: *filter.RotationIndex, CreatedAt: st.Started, SourceConfig: string(raw), Filters: filter, Partial: partial, FullJobCount: fullJobCount, SelectedJobCount: len(jobs)}
		if err := SavePlan(dir, ResolvedPlan{Metadata: *st.Plan, Jobs: jobs}); err != nil {
			log.Print(err)
			return 3
		}
	}
	if err := SaveState(dir, st); err != nil {
		log.Print(err)
		return 3
	}
	code := executeRun(cfg, st, dir, *customStartup, vmMetadata, vmScopes)
	return code
}

// runDirFresh rejects a run dir that already holds a state.json — that is a
// prior run's record; use `citrun resume` instead of overwriting it.
func runDirFresh(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "state.json")); err == nil {
		return fmt.Errorf("%s already contains state.json (a prior run) — use `citrun resume %s` or pick a new -run-dir", dir, dir)
	}
	return nil
}

// userHome is a variable so tests can redirect HOME-based lookups.
var userHome = os.UserHomeDir

func executeRun(cfg *Config, st *RunState, dir, customStartup string, vmMetadata map[string]string, vmScopes []string) int {
	start := time.Now()
	ex := newDockerExecutor(cfg.Project, st.RunID, cfg.DockerImage, customStartup, vmMetadata, vmScopes)
	sched := NewScheduler(cfg, st, ex, realClock{}, dir)

	admitCtx, stopAdmit := context.WithCancel(context.Background())
	jobCtx, killJobs := context.WithCancel(context.Background())
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		log.Print("interrupt: draining (no new jobs; Ctrl-C again to kill running containers)")
		stopAdmit()
		<-sig
		log.Print("second interrupt: killing containers")
		killJobs()
	}()

	stopTicker := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopTicker:
				return
			case <-time.After(30 * time.Second):
				if snap, err := LoadState(dir); err == nil {
					fmt.Println(RenderTicker(snap, time.Now()))
				}
			}
		}
	}()

	err := sched.Run(admitCtx, jobCtx)
	close(stopTicker)
	signal.Stop(sig)
	if err != nil {
		log.Printf("scheduler: %v", err)
		return 3
	}
	final, err := LoadState(dir)
	if err != nil {
		log.Print(err)
		return 3
	}
	md, _ := BuildReport(final, dir, 15)
	fmt.Println(md)
	fmt.Printf("\n  Total time: %s\n", formatTotalTime(time.Since(start)))
	if err := writeReportFiles(dir, final, 15); err != nil {
		log.Printf("WARN: write report files: %v", err)
	}
	// Exit-code contract for `citrun run` and `citrun rerun-failed`, consumed
	// by the GCE pipeline via the status.txt marker: 0 = all jobs passed
	// (quarantined jobs do not fail the run); 1 = at least one real test
	// failure; 2 = only infrastructure failures, no real test failures (the
	// pipeline reports this as UNSTABLE instead of FAILURE); 3 = citrun
	// internal error (bad config, scheduler failure, usage). Code 2 is
	// reserved for the infra-only verdict and must never be returned for an
	// internal error. flag.ExitOnError paths (bad flag, -h) exit 2 via the
	// flag package; the pipeline always passes fixed flags, so that path is
	// not marker-relevant.
	code := finalExitCode(final)
	switch code {
	case 1:
		fmt.Println("citrun exit 1: real test failures")
	case 2:
		fmt.Println("citrun exit 2: infra-only failures, no real test failures")
	}
	return code
}

// finalExitCode maps terminal job states to the process exit code: 1 if any
// job failed a real test, else 2 if any job failed on infrastructure (the
// pipeline reports that as UNSTABLE), else 0. A real failure outranks an
// infra failure so a mixed run is still red.
func finalExitCode(final *RunState) int {
	infra := false
	for _, rec := range final.Jobs {
		switch rec.Status {
		case StatusFailedReal:
			return 1
		case StatusFailedInfra:
			infra = true
		}
	}
	if infra {
		return 2
	}
	return 0
}

// formatTotalTime renders a wall-clock duration as "66m 33s" (minutes are
// not capped at 60; sub-minute durations render as "42s").
func formatTotalTime(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return d.String()
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func printPlan(jobs []Job) {
	perConfig := map[string]int{}
	perConfigQ := map[string]int{}
	var order []string
	for _, j := range jobs {
		if perConfig[j.Config] == 0 && perConfigQ[j.Config] == 0 {
			order = append(order, j.Config)
		}
		perConfig[j.Config]++
		if j.Quarantined != "" {
			perConfigQ[j.Config]++
		}
	}
	total, totalQ := 0, 0
	for _, c := range order {
		fmt.Printf("%-16s %5d jobs  (%d quarantined)\n", c, perConfig[c], perConfigQ[c])
		total += perConfig[c]
		totalQ += perConfigQ[c]
	}
	fmt.Printf("%-16s %5d jobs  (%d quarantined)\n", "TOTAL", total, totalQ)
}
