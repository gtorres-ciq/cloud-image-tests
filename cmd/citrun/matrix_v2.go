package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

func v2Identity(parts ...string) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("v2-%x", sha256.Sum256(b))
}
func ExpandV2(cfg *Config, f JobFilter, week int64) ([]Job, error) {
	var jobs []Job
	ids := map[string]bool{}
	semantic := map[string]bool{}
	effectiveIDs := map[string]bool{}
	effectiveSemantic := map[string]bool{}
	for _, p := range cfg.V2.Matrix {
		set := cfg.V2.ImageSets[p.ImageSet]
		var groups [][]string
		var names []string
		if p.Groups != nil {
			for _, name := range p.Groups {
				groups = append(groups, cfg.V2.HardwareGroups[name])
				names = append(names, name)
			}
		} else {
			groups = [][]string{p.Shapes}
			names = []string{""}
		}
		type choice struct{ shape, group string }
		var candidates []choice
		for k, g := range groups {
			for _, sh := range g {
				candidates = append(candidates, choice{sh, names[k]})
			}
		}
		for i, img := range set.Images {
			if p.Selection == "one_image" && i != rotateIndex(0, week, len(set.Images)) {
				continue
			}
			selected := candidates
			switch p.Selection {
			case "one_per_image":
				selected = []choice{candidates[rotateIndex(i, week, len(candidates))]}
			case "each_group":
				selected = nil
				for k, g := range groups {
					selected = append(selected, choice{g[rotateIndex(i, week, len(g))], names[k]})
				}
			}
			for _, choice := range selected {
				sh := cfg.Shapes[choice.shape]
				full, base := fullImage(cfg.ImagePrefix, img)
				for _, suite := range p.Suites {
					su := cfg.Suites[suite]
					vms := su.VMs
					if vms < 1 {
						vms = 1
					}
					args := su.ManagerArgs
					if p.ManagerArgs != nil {
						args = p.ManagerArgs
					}
					variant := p.Variant
					if variant == "" {
						variant = "default"
					}
					zs := sh.ZoneSet
					if p.ZoneSet != "" {
						zs = p.ZoneSet
					}
					j := Job{Config: p.Name, Image: full, BaseImage: base, SourceImage: full, Shape: choice.shape, Suite: suite, Arch: sh.Arch, CPUCost: sh.CPUs * vms, BudgetKey: sh.Family, Series: shapeSeries(choice.shape), MaxParallel: sh.MaxParallel, Networks: su.Networks, Subnets: su.Subnets, Zones: append([]string(nil), cfg.ZoneSets[zs]...), Timeout: su.Timeout, Est: su.Est, Quarantined: p.Quarantine, SchemaVersion: 2, RotationIndex: week, Group: choice.group, Variant: variant, ManagerArgs: append([]string(nil), args...), CPUReservations: append([]CPUReservation(nil), p.CPUReservations...)}
					if p.Timeout != 0 {
						j.Timeout = p.Timeout
					}
					if len(j.CPUReservations) > 0 {
						j.CPUCost = 0
						for _, r := range j.CPUReservations {
							j.CPUCost += r.CPUs
						}
					}
					if !keepJob(cfg, &j) {
						return nil, fmt.Errorf("policy %s: rule removes required coverage for %s/%s/%s", p.Name, base, j.Shape, suite)
					}
					applyQuarantine(cfg, &j)
					// Identity and semantic duplicate checks cover the complete plan before filters/tiers.
					zoneChoices := []string{""}
					if p.EachZone {
						zoneChoices = j.Zones
					}
					for _, zone := range zoneChoices {
						id := v2Identity(p.Name, full, j.Shape, suite, variant, zone)
						sem := v2Identity(full, j.Shape, suite, variant, zone)
						if ids[id] || semantic[sem] {
							return nil, fmt.Errorf("duplicate v2 job for %s/%s/%s variant %s", full, j.Shape, suite, variant)
						}
						ids[id] = true
						semantic[sem] = true
					}
					tz, inTier := tierZones(cfg, f.Tier, j.Shape)
					if !inTier {
						continue
					}
					if tz != nil {
						j.Zones = append([]string(nil), tz...)
					}
					if len(j.Zones) == 0 {
						return nil, fmt.Errorf("policy %s: empty zone selection", p.Name)
					}
					effectiveZones := []string{""}
					if p.EachZone {
						effectiveZones = j.Zones
					}
					for _, zone := range effectiveZones {
						id := v2Identity(p.Name, full, j.Shape, suite, variant, zone)
						sem := v2Identity(full, j.Shape, suite, variant, zone)
						if effectiveIDs[id] || effectiveSemantic[sem] {
							return nil, fmt.Errorf("duplicate effective v2 job after tier selection for %s/%s/%s", full, j.Shape, suite)
						}
						effectiveIDs[id] = true
						effectiveSemantic[sem] = true
					}
					if p.EachZone {
						for _, zone := range j.Zones {
							z := j
							z.Zones = []string{zone}
							z.ID = v2Identity(p.Name, full, j.Shape, suite, variant, zone)
							if f.admits(z) {
								jobs = append(jobs, z)
							}
						}
					} else {
						j.ID = v2Identity(p.Name, full, j.Shape, suite, variant, "")
						if f.admits(j) {
							jobs = append(jobs, j)
						}
					}
				}
			}
		}
	}
	// Share the existing special shapevalidation path, preserving its IDs.
	legacy := *cfg
	legacy.SchemaVersion = 1
	legacy.V2 = nil
	legacy.Matrix = nil
	sv, err := ExpandJobs(&legacy, f)
	if err != nil {
		return nil, err
	}
	for _, j := range sv {
		j.SchemaVersion = 2
		j.RotationIndex = week
		j.SourceImage = j.Image
		j.Variant = "default"
		jobs = append(jobs, j)
	}
	return jobs, nil
}
func expansionWeek(cfg *Config, f JobFilter) int64 {
	if f.RotationIndex != nil {
		return *f.RotationIndex
	}
	epoch, _ := time.Parse("2006-01-02", cfg.V2.Rotation.Epoch)
	return WeekIndex(time.Now(), epoch)
}
