package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

type PlanMetadata struct {
	Filters          JobFilter
	Partial          bool
	FullJobCount     int
	SelectedJobCount int
	SchemaVersion    int
	RotationIndex    int64
	CreatedAt        time.Time
	SourceConfig     string
}
type ResolvedPlan struct {
	Metadata PlanMetadata
	Jobs     []Job
}
type ManagerProbe func(context.Context, string) (map[string]bool, error)

func checkPlanArguments(ctx context.Context, image string, jobs []Job, probe ManagerProbe, extraRequired ...string) error {
	active := false
	for _, j := range jobs {
		if j.Quarantined == "" {
			active = true
			break
		}
	}
	if !active {
		return nil
	}
	caps, err := probe(ctx, image)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Quarantined != "" {
			continue
		}
		required := []string{"project", "filter", "images", "zones", "parallel_count", "out_path", "timeout"}
		if j.Suite == "shapevalidation" {
			required = append(required, "shapevalidation_test_filter")
		} else if j.Arch == "arm64" {
			required = append(required, "arm64_shape")
		} else {
			required = append(required, "x86_shape")
		}
		required = append(required, extraRequired...)
		for _, name := range required {
			if _, ok := caps[name]; !ok {
				return fmt.Errorf("manager does not support required runner option -%s", name)
			}
		}
		if err := ValidateManagerArgs(j.ManagerArgs, caps); err != nil {
			return fmt.Errorf("policy %s suite %s: %w", j.Config, j.Suite, err)
		}
	}
	return nil
}
func PrepareV2(ctx context.Context, image string, jobs []Job, probe ManagerProbe, resolver ImageResolver, extraRequired ...string) ([]Job, error) {
	if err := checkPlanArguments(ctx, image, jobs, probe, extraRequired...); err != nil {
		return nil, err
	}
	return ResolvePlanImages(ctx, jobs, resolver)
}
func SavePlan(dir string, plan ResolvedPlan) error {
	raw, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(p+".tmp", raw, 0600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// WriteV2Plan is deliberately offline: family resolution and manager capability
// checks are shown as deferred, never silently claimed as verified.
func WriteV2Plan(w io.Writer, jobs []Job, week int64, partial bool) error {
	scope := "full"
	if partial {
		scope = "partial"
	}
	if _, err := fmt.Fprintf(w, "schema_version=2 rotation_index=%d selection=%s\nImage resolution and manager capabilities: deferred to live preflight\n", week, scope); err != nil {
		return err
	}
	if len(jobs) == 0 {
		_, err := fmt.Fprintln(w, "No jobs match the selected filters/weekly sample. No assignments were rebalanced.")
		return err
	}
	active, quarantined := 0, 0
	for _, j := range jobs {
		kind := "estimated"
		if len(j.CPUReservations) > 0 {
			kind = "reserved"
		}
		status := "planned"
		if j.Quarantined != "" {
			status = "quarantined"
			quarantined++
		} else {
			active++
		}
		if _, err := fmt.Fprintf(w, "%s image=%s shape=%s group=%s suite=%s variant=%s args=%q cpu=%s:%v zones=%v status=%s reason=%q\n", j.Config, j.BaseImage, j.Shape, j.Group, j.Suite, j.Variant, j.ManagerArgs, kind, CPURequirements(j), j.Zones, status, j.Quarantined); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "Planned coverage only: %d active, %d quarantined; completed results determine executed coverage.\n", active, quarantined)
	return err
}
