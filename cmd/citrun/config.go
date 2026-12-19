// cmd/citrun/config.go
package main

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration wraps time.Duration so YAML accepts "35m" style values.
type Duration time.Duration

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(v)
	return nil
}

type Budgets struct {
	Networks    int                       `yaml:"networks"`
	Subnetworks int                       `yaml:"subnetworks"`
	Regions     map[string]map[string]int `yaml:"regions"`
}

type Shape struct {
	Arch        string `yaml:"arch"`
	CPUs        int    `yaml:"cpus"`
	Family      string `yaml:"family"`
	ZoneSet     string `yaml:"zone_set"`
	Metal       bool   `yaml:"metal"`
	MaxParallel int    `yaml:"max_parallel"`
}

type Suite struct {
	ManagerArgs []string `yaml:"manager_args"`
	VMs         int      `yaml:"vms"`
	Networks    int      `yaml:"networks"`
	Subnets     int      `yaml:"subnets"`
	Timeout     Duration `yaml:"timeout"`
	Est         Duration `yaml:"est"`
}

type MatrixConfig struct {
	Name     string   `yaml:"name"`
	Shapes   []string `yaml:"shapes"`
	Images   []string `yaml:"images"`
	Suites   []string `yaml:"suites"`
	EachZone bool     `yaml:"each_zone"`
}

type SuiteOnlyOnRule struct {
	Suites []string `yaml:"suites"`
	Shapes []string `yaml:"shapes"`
}
type KeepOnlyRule struct {
	Shapes []string `yaml:"shapes"`
	Suites []string `yaml:"suites"`
}
type DropRule struct {
	Shapes []string `yaml:"shapes"`
	Suites []string `yaml:"suites"`
	Images []string `yaml:"images"`
}
type ZoneSetRule struct {
	Shapes []string `yaml:"shapes"`
	Suites []string `yaml:"suites"`
	Set    string   `yaml:"set"`
}
type TimeoutRule struct {
	Shapes []string `yaml:"shapes"`
	Value  Duration `yaml:"value"`
}

type Rule struct {
	SuiteOnlyOn *SuiteOnlyOnRule `yaml:"suite_only_on"`
	KeepOnly    *KeepOnlyRule    `yaml:"keep_only"`
	Drop        *DropRule        `yaml:"drop"`
	ZoneSet     *ZoneSetRule     `yaml:"zone_set"`
	Timeout     *TimeoutRule     `yaml:"timeout"`
}

type QuarantineEntry struct {
	Image  string `yaml:"image"`
	Shape  string `yaml:"shape"`
	Suite  string `yaml:"suite"`
	Reason string `yaml:"reason"`
}

// TierEntry pins one shape to an explicit zone sweep for a tier run; a shape
// absent from a tier's list does not run in that tier.
type TierEntry struct {
	Shape string   `yaml:"shape"`
	Zones []string `yaml:"zones"`
}

type Family struct {
	Name       string `yaml:"name"`
	Shape      string `yaml:"shape"`
	CPUs       int    `yaml:"cpus"`
	Family     string `yaml:"family"`
	Arch       string `yaml:"arch"`
	ZoneSet    string `yaml:"zone_set"`
	PinnedZone string `yaml:"pinned_zone"`
}

type SVConfig struct {
	Tier      string   `yaml:"tier"`
	Images    []string `yaml:"images"`
	ArmImages []string `yaml:"arm_images"`
	Families  []Family `yaml:"families"`
}

// Retries holds the per-job retry caps and backoff base. Caps count
// scheduler-classified failures (stockout counts completed zone sweeps, the
// rest count attempts); see scheduler.go for the state machine. Failure
// counts retries after the first real failure (0 = never retry a fail);
// exhausted fail retries end as failed_real, not failed_infra.
type Retries struct {
	Stockout     int      `yaml:"stockout"`
	Quota        int      `yaml:"quota"`
	Timeout      int      `yaml:"timeout"`
	Infra        int      `yaml:"infra"`
	Error        int      `yaml:"error"`
	Failure      int      `yaml:"failure"`
	CooldownBase Duration `yaml:"cooldown_base"`
	CooldownMax  Duration `yaml:"cooldown_max"`
}

type Config struct {
	SourceYAML      []byte                 `yaml:"-"`
	SchemaVersion   int                    `yaml:"schema_version"`
	V2              *ConfigV2              `yaml:"-"`
	Project         string                 `yaml:"project"`
	ImagePrefix     string                 `yaml:"image_prefix"`
	DockerImage     string                 `yaml:"docker_image"`
	ContainerCap    int                    `yaml:"container_cap"`
	SafetyFactor    float64                `yaml:"safety_factor"`
	Budgets         Budgets                `yaml:"budgets"`
	ZoneSets        map[string][]string    `yaml:"zone_sets"`
	Shapes          map[string]Shape       `yaml:"shapes"`
	Suites          map[string]Suite       `yaml:"suites"`
	Matrix          []MatrixConfig         `yaml:"matrix"`
	Rules           []Rule                 `yaml:"rules"`
	Quarantine      []QuarantineEntry      `yaml:"quarantine"`
	Tiers           map[string][]TierEntry `yaml:"tiers"`
	ShapeValidation SVConfig               `yaml:"shapevalidation"`
	Retries         Retries                `yaml:"retries"`
}

func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("%s: expected exactly one YAML document", path)
	}
	if len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: config must be a mapping", path)
	}

	version := 1
	if n := yamlField(root.Content[0], "schema_version"); n != nil {
		if n.Tag != "!!int" {
			return nil, fmt.Errorf("schema_version must be an integer")
		}
		if err := n.Decode(&version); err != nil {
			return nil, err
		}
	}
	if version != 1 && version != 2 {
		return nil, fmt.Errorf("unsupported schema_version %d", version)
	}
	var v2 *ConfigV2
	if version == 2 {
		if err := uniqueYAML(root.Content[0]); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		v2, err = extractV2(root.Content[0])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	var cfg Config
	cfg.SafetyFactor = -1
	if version == 2 {
		cfg.SafetyFactor = 1.0
	}
	normalized, err := yaml.Marshal(&root)
	if err != nil {
		return nil, err
	}
	strict := yaml.NewDecoder(bytes.NewReader(normalized))
	strict.KnownFields(true)
	if err := strict.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cfg.SchemaVersion = version
	cfg.V2 = v2
	if version == 1 {
		for name, su := range cfg.Suites {
			if su.ManagerArgs != nil {
				return nil, fmt.Errorf("suite %s: manager_args requires schema_version 2", name)
			}
		}
	}
	if cfg.DockerImage == "" {
		cfg.DockerImage = "cloud-image-tests"
	}
	if cfg.ContainerCap == 0 {
		cfg.ContainerCap = 80
	}
	if cfg.SafetyFactor == -1 && version == 1 {
		cfg.SafetyFactor = 0.8
		if version == 2 {
			cfg.SafetyFactor = 1.0
		}
	}
	// Retry caps of 0 are meaningless, so zero doubles as "absent" (no
	// sentinel needed, unlike safety_factor above).
	if cfg.Retries.Stockout == 0 {
		cfg.Retries.Stockout = defaultCapStockout
	}
	if cfg.Retries.Quota == 0 {
		cfg.Retries.Quota = defaultCapQuota
	}
	if cfg.Retries.Timeout == 0 {
		cfg.Retries.Timeout = defaultCapTimeout
	}
	if cfg.Retries.Infra == 0 {
		cfg.Retries.Infra = defaultCapInfra
	}
	if cfg.Retries.Error == 0 {
		cfg.Retries.Error = defaultCapError
	}
	if cfg.Retries.CooldownBase == 0 {
		cfg.Retries.CooldownBase = Duration(defaultCooldownBase)
	}
	// The backoff doubles per completed sweep/hit; without a configured cap it
	// is clamped at 32x the base (64m at the default 120s), matching the
	// historical quota-cooldown ceiling.
	if cfg.Retries.CooldownMax == 0 {
		cfg.Retries.CooldownMax = Duration(32 * time.Duration(cfg.Retries.CooldownBase))
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if version == 2 {
		if err := ValidateV2(&cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	cfg.SourceYAML = append([]byte(nil), raw...)
	return &cfg, nil
}

func zoneRegion(zone string) string {
	i := strings.LastIndex(zone, "-")
	if i < 0 {
		return zone
	}
	return zone[:i]
}

func (c *Config) Validate() error {
	if c.Project == "" {
		return fmt.Errorf("project is required")
	}
	if c.Retries.Stockout < 1 {
		return fmt.Errorf("retries.stockout must be >= 1, got %d", c.Retries.Stockout)
	}
	if c.Retries.Quota < 1 {
		return fmt.Errorf("retries.quota must be >= 1, got %d", c.Retries.Quota)
	}
	if c.Retries.Timeout < 1 {
		return fmt.Errorf("retries.timeout must be >= 1, got %d", c.Retries.Timeout)
	}
	if c.Retries.Infra < 1 {
		return fmt.Errorf("retries.infra must be >= 1, got %d", c.Retries.Infra)
	}
	if c.Retries.Error < 1 {
		return fmt.Errorf("retries.error must be >= 1, got %d", c.Retries.Error)
	}
	if c.Retries.Failure < 0 {
		return fmt.Errorf("retries.failure must be >= 0, got %d", c.Retries.Failure)
	}
	if c.Retries.CooldownBase <= 0 {
		return fmt.Errorf("retries.cooldown_base must be > 0, got %v", c.Retries.CooldownBase)
	}
	if c.Retries.CooldownMax < c.Retries.CooldownBase {
		return fmt.Errorf("retries.cooldown_max must be >= cooldown_base, got %v < %v", c.Retries.CooldownMax, c.Retries.CooldownBase)
	}
	if c.SafetyFactor <= 0 || c.SafetyFactor > 1 || (c.SchemaVersion == 2 && math.IsNaN(c.SafetyFactor)) {
		return fmt.Errorf("safety_factor must be in (0,1], got %v", c.SafetyFactor)
	}
	for name, zones := range c.ZoneSets {
		for _, z := range zones {
			if _, ok := c.Budgets.Regions[zoneRegion(z)]; !ok {
				return fmt.Errorf("zone_set %s: zone %s has no budgets for region %s", name, z, zoneRegion(z))
			}
		}
	}
	for name, s := range c.Shapes {
		if _, ok := c.ZoneSets[s.ZoneSet]; !ok {
			return fmt.Errorf("shape %s: unknown zone_set %q", name, s.ZoneSet)
		}
		if s.CPUs <= 0 {
			return fmt.Errorf("shape %s: cpus must be > 0", name)
		}
	}
	for name, s := range c.Suites {
		if s.Timeout <= 0 {
			return fmt.Errorf("suite %s: timeout must be set", name)
		}
	}
	for _, m := range c.Matrix {
		for _, sh := range m.Shapes {
			shape, ok := c.Shapes[sh]
			if !ok {
				return fmt.Errorf("matrix %s: unknown shape %q", m.Name, sh)
			}
			if m.EachZone && len(c.ZoneSets[shape.ZoneSet]) == 0 {
				return fmt.Errorf("matrix %s: each_zone shape %q has no zones in zone_set %q", m.Name, sh, shape.ZoneSet)
			}
		}
		for _, su := range m.Suites {
			if _, ok := c.Suites[su]; !ok {
				return fmt.Errorf("matrix %s: unknown suite %q", m.Name, su)
			}
		}
	}
	for i, r := range c.Rules {
		n := 0
		if r.SuiteOnlyOn != nil {
			n++
			if len(r.SuiteOnlyOn.Suites) == 0 {
				return fmt.Errorf("rule %d: suite_only_on requires non-empty suites", i)
			}
			if len(r.SuiteOnlyOn.Shapes) == 0 {
				return fmt.Errorf("rule %d: suite_only_on requires non-empty shapes", i)
			}
		}
		if r.KeepOnly != nil {
			n++
			if len(r.KeepOnly.Shapes) == 0 {
				return fmt.Errorf("rule %d: keep_only requires non-empty shapes", i)
			}
			if len(r.KeepOnly.Suites) == 0 {
				return fmt.Errorf("rule %d: keep_only requires non-empty suites", i)
			}
		}
		if r.Drop != nil {
			n++
			if len(r.Drop.Shapes) == 0 && len(r.Drop.Suites) == 0 && len(r.Drop.Images) == 0 {
				return fmt.Errorf("rule %d: drop requires non-empty shapes/suites/images", i)
			}
		}
		if r.ZoneSet != nil {
			n++
			if len(r.ZoneSet.Shapes) == 0 {
				return fmt.Errorf("rule %d: zone_set requires non-empty shapes", i)
			}
			if _, ok := c.ZoneSets[r.ZoneSet.Set]; !ok {
				return fmt.Errorf("rule %d: unknown zone_set %q", i, r.ZoneSet.Set)
			}
		}
		if r.Timeout != nil {
			n++
			if len(r.Timeout.Shapes) == 0 {
				return fmt.Errorf("rule %d: timeout requires non-empty shapes", i)
			}
		}
		if n != 1 {
			return fmt.Errorf("rule %d: exactly one action required, got %d", i, n)
		}
	}
	for i, q := range c.Quarantine {
		if q.Image == "" && q.Shape == "" && q.Suite == "" {
			return fmt.Errorf("quarantine %d: needs image, shape, or suite", i)
		}
	}
	for name, entries := range c.Tiers {
		if len(entries) == 0 {
			return fmt.Errorf("tier %s: needs at least one entry", name)
		}
		seen := map[string]bool{}
		for i, e := range entries {
			if e.Shape == "" {
				return fmt.Errorf("tier %s entry %d: shape is required", name, i)
			}
			if _, ok := c.Shapes[e.Shape]; !ok {
				return fmt.Errorf("tier %s entry %d: unknown shape %q", name, i, e.Shape)
			}
			if seen[e.Shape] {
				return fmt.Errorf("tier %s: duplicate entry for shape %s", name, e.Shape)
			}
			seen[e.Shape] = true
			if len(e.Zones) == 0 {
				return fmt.Errorf("tier %s entry %d: zones must be non-empty", name, i)
			}
			for _, z := range e.Zones {
				if _, ok := c.Budgets.Regions[zoneRegion(z)]; !ok {
					return fmt.Errorf("tier %s entry %d: zone %s has no budgets for region %s", name, i, z, zoneRegion(z))
				}
			}
		}
	}
	if tier := c.ShapeValidation.Tier; tier != "" {
		if _, ok := c.Tiers[tier]; !ok {
			return fmt.Errorf("shapevalidation: unknown tier %q", tier)
		}
	}
	for _, f := range c.ShapeValidation.Families {
		if f.PinnedZone == "" && f.ZoneSet == "" {
			return fmt.Errorf("shapevalidation family %s: needs pinned_zone or zone_set", f.Name)
		}
		if f.PinnedZone != "" {
			if _, ok := c.Budgets.Regions[zoneRegion(f.PinnedZone)]; !ok {
				return fmt.Errorf("shapevalidation family %s: pinned zone %s has no budgets", f.Name, f.PinnedZone)
			}
		} else if _, ok := c.ZoneSets[f.ZoneSet]; !ok {
			return fmt.Errorf("shapevalidation family %s: unknown zone_set %q", f.Name, f.ZoneSet)
		}
	}
	return nil
}
