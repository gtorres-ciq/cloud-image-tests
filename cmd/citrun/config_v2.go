package main

import (
	"bytes"
	"fmt"
	"gopkg.in/yaml.v3"
	"strings"
	"time"
)

type RotationConfig struct {
	Period string `yaml:"period"`
	Epoch  string `yaml:"epoch"`
}
type ImageSet struct {
	Arch   string   `yaml:"arch"`
	Images []string `yaml:"images"`
}
type CPUReservation struct {
	Family string `yaml:"family"`
	CPUs   int    `yaml:"cpus"`
}
type Policy struct {
	Name            string           `yaml:"name"`
	ImageSet        string           `yaml:"image_set"`
	Suites          []string         `yaml:"suites"`
	Selection       string           `yaml:"selection"`
	Shapes          []string         `yaml:"shapes"`
	Groups          []string         `yaml:"groups"`
	Variant         string           `yaml:"variant"`
	ManagerArgs     []string         `yaml:"manager_args"`
	ZoneSet         string           `yaml:"zone_set"`
	Timeout         Duration         `yaml:"timeout"`
	CPUReservations []CPUReservation `yaml:"cpu_reservations"`
	EachZone        bool             `yaml:"each_zone"`
	Quarantine      string           `yaml:"quarantine"`
}
type ConfigV2 struct {
	Rotation       RotationConfig      `yaml:"rotation"`
	ImageSets      map[string]ImageSet `yaml:"image_sets"`
	HardwareGroups map[string][]string `yaml:"hardware_groups"`
	Matrix         []Policy            `yaml:"matrix"`
}

func yamlField(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
func uniqueYAML(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Tag != "!!str" {
				return fmt.Errorf("mapping keys must be strings at line %d", k.Line)
			}
			if seen[k.Value] {
				return fmt.Errorf("duplicate YAML key %q", k.Value)
			}
			seen[k.Value] = true
		}
	}
	for _, c := range n.Content {
		if err := uniqueYAML(c); err != nil {
			return err
		}
	}
	return nil
}
func extractV2(root *yaml.Node) (*ConfigV2, error) {
	v2root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	var remaining []*yaml.Node
	for i := 0; i < len(root.Content); i += 2 {
		key := root.Content[i].Value
		if key == "matrix" {
			for _, policy := range root.Content[i+1].Content {
				if q := yamlField(policy, "quarantine"); q != nil && (q.Tag != "!!str" || strings.TrimSpace(q.Value) == "") {
					return nil, fmt.Errorf("policy quarantine must have a nonblank reason")
				}
			}
		}
		switch key {
		case "rotation", "image_sets", "hardware_groups", "matrix":
			v2root.Content = append(v2root.Content, root.Content[i:i+2]...)
		default:
			remaining = append(remaining, root.Content[i:i+2]...)
		}
	}
	raw, err := yaml.Marshal(v2root)
	if err != nil {
		return nil, err
	}
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	var v ConfigV2
	if err = d.Decode(&v); err != nil {
		return nil, err
	}
	root.Content = remaining
	return &v, nil
}
func nonemptyUnique(xs []string) bool {
	if len(xs) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, x := range xs {
		if strings.TrimSpace(x) == "" || seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}
func ValidateV2(c *Config) error {
	v := c.V2
	for name, zones := range c.ZoneSets {
		if !nonemptyUnique(zones) {
			return fmt.Errorf("zone_set %s: zones must be nonempty and unique", name)
		}
	}
	for name, entries := range c.Tiers {
		for _, e := range entries {
			if !nonemptyUnique(e.Zones) {
				return fmt.Errorf("tier %s: zones must be nonempty and unique", name)
			}
		}
	}
	for _, q := range c.Quarantine {
		if strings.TrimSpace(q.Reason) == "" {
			return fmt.Errorf("v2 quarantine requires a nonblank reason")
		}
	}

	for name, su := range c.Suites {
		if err := ValidateManagerArgs(su.ManagerArgs, nil); err != nil {
			return fmt.Errorf("suite %s: %w", name, err)
		}
	}
	epoch, err := time.Parse("2006-01-02", v.Rotation.Epoch)
	if err != nil || epoch.Weekday() != time.Monday || v.Rotation.Period != "week" {
		return fmt.Errorf("rotation requires period week and a Monday epoch YYYY-MM-DD")
	}
	if len(v.ImageSets) == 0 || len(v.Matrix) == 0 {
		return fmt.Errorf("v2 requires image_sets and matrix policies")
	}
	for name, set := range v.ImageSets {
		if strings.TrimSpace(name) == "" || !nonemptyUnique(set.Images) || (set.Arch != "x86" && set.Arch != "arm64") {
			return fmt.Errorf("image_set %s: invalid architecture or image list", name)
		}
	}
	for name, group := range v.HardwareGroups {
		if strings.TrimSpace(name) == "" || !nonemptyUnique(group) {
			return fmt.Errorf("hardware_group %s: candidates must be nonempty and unique", name)
		}
		for _, sh := range group {
			if _, ok := c.Shapes[sh]; !ok {
				return fmt.Errorf("hardware_group %s: unknown shape %s", name, sh)
			}
		}
	}
	names := map[string]bool{}
	for _, p := range v.Matrix {
		fail := func(s string) error { return fmt.Errorf("policy %s: %s", p.Name, s) }
		if strings.TrimSpace(p.Name) == "" || p.Name == "shapevalidation" || names[p.Name] {
			return fail("name must be unique, nonempty and not shapevalidation")
		}
		names[p.Name] = true
		set, ok := v.ImageSets[p.ImageSet]
		if !ok {
			return fail("unknown image_set")
		}
		if !nonemptyUnique(p.Suites) {
			return fail("suites must be nonempty and unique")
		}
		for _, su := range p.Suites {
			if _, ok := c.Suites[su]; !ok {
				return fail("unknown suite " + su)
			}
		}
		if (p.Shapes != nil) == (p.Groups != nil) {
			return fail("specify exactly one of shapes or groups")
		}
		var groups [][]string
		if p.Groups != nil {
			if !nonemptyUnique(p.Groups) {
				return fail("groups must be nonempty and unique")
			}
			for _, name := range p.Groups {
				g, ok := v.HardwareGroups[name]
				if !ok {
					return fail("unknown group " + name)
				}
				groups = append(groups, g)
			}
		} else {
			groups = [][]string{p.Shapes}
		}
		var candidates []string
		for _, g := range groups {
			candidates = append(candidates, g...)
		}
		if !nonemptyUnique(candidates) {
			return fail("candidates must be nonempty, unique and nonoverlapping")
		}
		for _, name := range candidates {
			sh, ok := c.Shapes[name]
			if !ok {
				return fail("unknown shape " + name)
			}
			if sh.Arch != set.Arch {
				return fail("image/shape architecture mismatch")
			}
			zs := sh.ZoneSet
			if p.ZoneSet != "" {
				zs = p.ZoneSet
			}
			if len(c.ZoneSets[zs]) == 0 {
				return fail("zone_set must exist and be nonempty")
			}
		}
		switch p.Selection {
		case "all":
			if p.Shapes == nil {
				return fail("all requires shapes")
			}
		case "one_image":
			if p.Shapes == nil || len(p.Shapes) != 1 {
				return fail("one_image requires exactly one shape")
			}
		case "one_per_image":
			if len(set.Images) < len(candidates) {
				return fail("not enough images to cover all candidates")
			}
		case "each_group":
			if p.Groups == nil {
				return fail("each_group requires groups")
			}
			for _, g := range groups {
				if len(set.Images) < len(g) {
					return fail("not enough images to cover group")
				}
			}
		default:
			return fail("unknown selection policy")
		}
		if err := ValidateManagerArgs(p.ManagerArgs, nil); err != nil {
			return fail(err.Error())
		}
		if p.Timeout < 0 {
			return fail("timeout must be positive")
		}
		if p.CPUReservations != nil {
			if len(p.CPUReservations) == 0 {
				return fail("cpu_reservations cannot be empty")
			}
			total := 0
			for _, r := range p.CPUReservations {
				if strings.TrimSpace(r.Family) == "" || r.CPUs <= 0 || r.CPUs > int(^uint(0)>>1)-total {
					return fail("invalid or overflowing CPU reservation")
				}
				total += r.CPUs
			}
		}
	}
	return nil
}
