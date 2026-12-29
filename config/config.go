// Package config loads optional TOML configuration for evict targets and doctor checks.
package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/alexrios/evict/internal/eviction"
	"github.com/alexrios/evict/paths"
)

// File represents the root TOML configuration structure.
type File struct {
	Mode    string         `toml:"mode"` // "merge" (default) or "replace"
	Size    string         `toml:"size"` // "apparent" (default) or "allocated"
	Targets []TargetConfig `toml:"target"`
	Checks  []CheckConfig  `toml:"check"`
}

// TargetConfig declares a custom or overridden cache eviction target.
type TargetConfig struct {
	Name     string   `toml:"name"`
	Category string   `toml:"category"`
	Path     string   `toml:"path"`
	OS       string   `toml:"os"` // optional: "linux" | "darwin"
	MaxAge   string   `toml:"max_age"`
	MinAge   string   `toml:"min_age"`
	MaxSize  string   `toml:"max_size"`
	PruneCmd []string `toml:"prune_cmd"`
	Note     string   `toml:"note"`
	Disabled bool     `toml:"disabled"`
}

// CheckConfig declares a doctor diagnostic check.
type CheckConfig struct {
	Name       string   `toml:"name"`
	Type       string   `toml:"type"` // "journald" | "docker" | "env" | "command"
	OS         string   `toml:"os"`   // optional: "linux" | "darwin"
	Enabled    *bool    `toml:"enabled"`
	Var        string   `toml:"var"`         // for type="env"
	Cmd        []string `toml:"cmd"`         // for type="command"
	ExpectExit *int     `toml:"expect_exit"` // for type="command" (default 0)
	Message    string   `toml:"message"`
	Suggestion string   `toml:"suggestion"`
}

// Resolved holds the merged targets and checks ready for execution.
type Resolved struct {
	ConfigPath string
	Targets    []paths.Target
	Checks     []CheckConfig
	Allocated  bool // sizes and limits count allocated disk space
}

// DefaultPath returns the OS-standard config path (~/.config/evict/config.toml on Linux).
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return ""
		}
		return filepath.Join(home, ".config", "evict", "config.toml")
	}
	return filepath.Join(dir, "evict", "config.toml")
}

// DefaultChecks returns the built-in doctor checks for the current OS.
func DefaultChecks() []CheckConfig {
	var checks []CheckConfig
	if runtime.GOOS == "linux" {
		checks = append(checks, CheckConfig{
			Name:    "journald",
			Type:    "journald",
			OS:      "linux",
			Enabled: new(true),
		})
	}
	checks = append(checks, CheckConfig{
		Name:    "docker",
		Type:    "docker",
		Enabled: new(true),
	})
	return checks
}

// Load reads configPath (if explicitly provided) or merges all *.toml files in the
// default config directory (~/.config/evict/*.toml on Linux), with config.toml loaded
// first followed by remaining *.toml files in lexical order.
// If no default config files exist, built-in defaults are returned with no error.
func Load(configPath string) (Resolved, error) {
	explicit := configPath != ""
	if !explicit {
		configPath = DefaultPath()
	}

	res := Resolved{
		ConfigPath: configPath,
		Targets:    paths.DefaultTargets(),
		Checks:     DefaultChecks(),
	}
	if configPath == "" {
		return res, nil
	}

	if explicit {
		data, err := os.ReadFile(configPath)
		if err != nil {
			return Resolved{}, fmt.Errorf("read config %s: %w", configPath, err)
		}
		return ParseInto(res, data, configPath)
	}

	files, err := discoverConfigFiles(filepath.Dir(configPath), filepath.Base(configPath))
	if err != nil {
		return Resolved{}, err
	}
	if len(files) == 0 {
		return res, nil
	}
	return LoadFiles(files)
}

// LoadFiles sequentially parses and merges each TOML file onto built-in defaults.
func LoadFiles(files []string) (Resolved, error) {
	res := Resolved{
		Targets: paths.DefaultTargets(),
		Checks:  DefaultChecks(),
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return Resolved{}, fmt.Errorf("read config %s: %w", path, err)
		}
		res, err = ParseInto(res, data, path)
		if err != nil {
			return Resolved{}, err
		}
	}
	return res, nil
}

func discoverConfigFiles(dir, primaryName string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read config dir %s: %w", dir, err)
	}

	var primary []string
	var extras []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if e.Name() == primaryName {
			primary = append(primary, full)
		} else {
			extras = append(extras, full)
		}
	}
	slices.Sort(extras)
	return append(primary, extras...), nil
}

// Parse decodes TOML bytes and merges (or replaces) built-in targets and checks.
func Parse(data []byte, sourcePath string) (Resolved, error) {
	return ParseInto(Resolved{
		Targets: paths.DefaultTargets(),
		Checks:  DefaultChecks(),
	}, data, sourcePath)
}

// ParseInto decodes TOML bytes and merges (or replaces) the provided base state.
func ParseInto(base Resolved, data []byte, sourcePath string) (Resolved, error) {
	var cfg File
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return Resolved{}, fmt.Errorf("parse %s: %w", sourcePath, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return Resolved{}, fmt.Errorf("parse %s: unknown config key(s): %v", sourcePath, undecoded)
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "replace" {
		return Resolved{}, fmt.Errorf("parse %s: invalid mode %q (expected \"merge\" or \"replace\")", sourcePath, cfg.Mode)
	}

	var baseTargets []paths.Target
	var baseChecks []CheckConfig
	var allocated bool
	if mode == "merge" {
		baseTargets = base.Targets
		baseChecks = base.Checks
		allocated = base.Allocated
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Size)) {
	case "":
	case "apparent":
		allocated = false
	case "allocated":
		allocated = true
	default:
		return Resolved{}, fmt.Errorf("parse %s: invalid size %q (expected \"apparent\" or \"allocated\")", sourcePath, cfg.Size)
	}

	targets, err := mergeTargets(baseTargets, cfg.Targets)
	if err != nil {
		return Resolved{}, fmt.Errorf("parse %s: %w", sourcePath, err)
	}
	checks, err := mergeChecks(baseChecks, cfg.Checks)
	if err != nil {
		return Resolved{}, fmt.Errorf("parse %s: %w", sourcePath, err)
	}

	return Resolved{
		ConfigPath: sourcePath,
		Targets:    targets,
		Checks:     checks,
		Allocated:  allocated,
	}, nil
}

func mergeTargets(base []paths.Target, overrides []TargetConfig) ([]paths.Target, error) {
	out := slices.Clone(base)
	for _, tc := range overrides {
		if tc.OS != "" && !strings.EqualFold(tc.OS, runtime.GOOS) {
			continue
		}
		name := strings.TrimSpace(tc.Name)
		if name == "" {
			return nil, errors.New("target missing required field \"name\"")
		}
		idx := slices.IndexFunc(out, func(t paths.Target) bool { return t.Name == name })
		if tc.Disabled {
			if idx >= 0 {
				out = slices.Delete(out, idx, idx+1)
			}
			continue
		}

		t := paths.Target{Name: name, MinAge: eviction.DefaultMinAge}
		if idx >= 0 {
			t = out[idx]
		}
		if tc.Category != "" {
			t.Category = tc.Category
		}
		if tc.Path != "" {
			dir, err := expandPath(tc.Path)
			if err != nil {
				return nil, fmt.Errorf("target %q path: %w", name, err)
			}
			t.Dir = dir
		}
		if tc.MaxAge != "" {
			d, err := ParseDuration(tc.MaxAge)
			if err != nil {
				return nil, fmt.Errorf("target %q max_age: %w", name, err)
			}
			t.MaxAge = d
		}
		if tc.MinAge != "" {
			d, err := ParseDuration(tc.MinAge)
			if err != nil {
				return nil, fmt.Errorf("target %q min_age: %w", name, err)
			}
			t.MinAge = d
		}
		if tc.MaxSize != "" {
			b, err := parseMaxSize(tc.MaxSize)
			if err != nil {
				return nil, fmt.Errorf("target %q max_size: %w", name, err)
			}
			t.MaxBytes = b
		}
		if tc.PruneCmd != nil {
			if len(tc.PruneCmd) == 0 {
				t.PruneCmd = nil
				t.IsDirOnly = false
			} else {
				t.PruneCmd = slices.Clone(tc.PruneCmd)
				t.IsDirOnly = true
			}
		}
		if tc.Note != "" {
			t.Note = tc.Note
		}
		if t.Dir == "" {
			return nil, fmt.Errorf("target %q missing required field \"path\"", name)
		}

		if idx >= 0 {
			out[idx] = t
		} else {
			out = append(out, t)
		}
	}
	for i, t := range out {
		if err := checkOverlap(out[:i], t); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// checkOverlap refuses a target that shares files with an earlier one: trimming the outer directory would delete files
// of the inner one, also while that is under its own limit.
func checkOverlap(earlier []paths.Target, t paths.Target) error {
	for _, e := range earlier {
		if contains(e.Dir, t.Dir) || contains(t.Dir, e.Dir) {
			return fmt.Errorf("target %q (%s) overlaps target %q (%s)", t.Name, t.Dir, e.Name, e.Dir)
		}
	}
	return nil
}

// contains reports whether inner is outer or below it, going by the paths alone.
func contains(outer, inner string) bool {
	rel, err := filepath.Rel(outer, inner)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

func mergeChecks(base []CheckConfig, overrides []CheckConfig) ([]CheckConfig, error) {
	out := slices.Clone(base)
	for _, cc := range overrides {
		if cc.OS != "" && !strings.EqualFold(cc.OS, runtime.GOOS) {
			continue
		}
		name := strings.TrimSpace(cc.Name)
		if name == "" {
			return nil, errors.New("check missing required field \"name\"")
		}
		if cc.Type != "" {
			switch cc.Type {
			case "journald", "docker", "env", "command":
			default:
				return nil, fmt.Errorf("check %q has unsupported type %q", name, cc.Type)
			}
		}
		idx := slices.IndexFunc(out, func(c CheckConfig) bool { return c.Name == name })
		if idx >= 0 {
			merged := out[idx]
			if cc.Type != "" {
				merged.Type = cc.Type
			}
			// Preserve existing Enabled state when omitted in a partial override.
			if cc.Enabled != nil {
				merged.Enabled = cc.Enabled
			}
			if cc.Var != "" {
				merged.Var = cc.Var
			}
			if len(cc.Cmd) > 0 {
				merged.Cmd = slices.Clone(cc.Cmd)
			}
			if cc.ExpectExit != nil {
				merged.ExpectExit = cc.ExpectExit
			}
			if cc.Message != "" {
				merged.Message = cc.Message
			}
			if cc.Suggestion != "" {
				merged.Suggestion = cc.Suggestion
			}
			out[idx] = merged
		} else {
			if cc.Type == "" {
				return nil, fmt.Errorf("check %q missing required field \"type\"", name)
			}
			cc.Name = name
			if cc.Enabled == nil {
				cc.Enabled = new(true)
			}
			out = append(out, cc)
		}
	}
	return out, nil
}

// droppedVariable matches what os.Expand removes without a call to its mapping: "${}", and "${" without an end.
var droppedVariable = regexp.MustCompile(`\$\{(\}|[^}]*$)`)

// expandPath refuses a malformed, unset or empty variable, which would turn "$CACHE/x" into "/x". "$$" stands for "$".
func expandPath(p string) (string, error) {
	if droppedVariable.MatchString(strings.ReplaceAll(p, "$$", "")) {
		return "", fmt.Errorf("malformed variable in %q", p)
	}
	var unset string
	p = os.Expand(p, func(name string) string {
		if name == "$" { // os.Expand reads "$$" as a variable of this name
			return "$"
		}
		value := os.Getenv(name)
		if value == "" && unset == "" {
			unset = name
		}
		return value
	})
	if unset != "" {
		return "", fmt.Errorf("$%s is not set", unset)
	}
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home, nil
		}
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return home + "/" + rest, nil // filepath.Join would hide a ".." from the runner, which refuses it
		}
	}
	return p, nil
}

var byteSuffixes = []struct {
	suffix string
	mult   int64
}{
	{"TIB", 1 << 40},
	{"GIB", 1 << 30},
	{"MIB", 1 << 20},
	{"KIB", 1 << 10},
	{"TB", 1_000_000_000_000},
	{"GB", 1_000_000_000},
	{"MB", 1_000_000},
	{"KB", 1_000},
	{"T", 1 << 40},
	{"G", 1 << 30},
	{"M", 1 << 20},
	{"K", 1 << 10},
	{"B", 1},
}

// ParseDuration accepts standard non-negative Go durations (e.g. "720h") plus day suffix (e.g. "30d").
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if numStr, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
		if err != nil || math.IsNaN(days) || math.IsInf(days, 0) || days < 0 {
			return 0, fmt.Errorf("invalid day duration %q", s)
		}
		ns := days * float64(24*time.Hour)
		if math.IsNaN(ns) || math.IsInf(ns, 0) || ns >= float64(math.MaxInt64) {
			return 0, fmt.Errorf("duration overflows int64: %q", s)
		}
		return time.Duration(ns), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("negative duration not allowed: %q", s)
	}
	return d, nil
}

// ParseBytes accepts non-negative numbers with optional B, K/KB/KiB, M/MB/MiB, G/GB/GiB, T/TB/TiB suffixes.
func ParseBytes(s string) (int64, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return 0, errors.New("empty size")
	}
	upper := strings.ToUpper(raw)
	unit := int64(1)
	numPart := upper

	for _, entry := range byteSuffixes {
		if trimmed, ok := strings.CutSuffix(upper, entry.suffix); ok {
			numPart = strings.TrimSpace(trimmed)
			unit = entry.mult
			break
		}
	}

	val, err := strconv.ParseFloat(numPart, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, fmt.Errorf("invalid byte size %q", s)
	}
	total := val * float64(unit)
	if math.IsNaN(total) || math.IsInf(total, 0) || total >= float64(math.MaxInt64) {
		return 0, fmt.Errorf("byte size overflows int64: %q", s)
	}
	return int64(total), nil
}

// parseMaxSize refuses a number without a unit, because a limit of 60 bytes instead of 60 GiB empties the cache.
func parseMaxSize(s string) (int64, error) {
	if n, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && n != 0 {
		return 0, fmt.Errorf("%q has no unit, such as GiB", s)
	}
	return ParseBytes(s)
}

// DefaultTOML returns an annotated starter config.toml template.
func DefaultTOML() string {
	return `# evict configuration (~/.config/evict/config.toml on Linux, ~/Library/Application Support/evict/config.toml on macOS)
# mode = "merge" extends/overrides built-in defaults; "replace" uses only entries listed here.
mode = "merge"

# What sizes and max_size count: "apparent" (default) is what the files hold, "allocated" the disk blocks they take,
# after compression. Use "allocated" when a quota or a full disk is the reason to trim.
# size = "allocated"

# Example: override a built-in target cap
# [[target]]
# name = "go-build"
# category = "go"
# max_age = "14d"
# max_size = "5GiB"

# Example: add a custom cache target
# [[target]]
# name = "whisper"
# category = "ml"
# path = "~/.cache/whisper"
# max_age = "60d"
# max_size = "2GiB"
# # A file used more recently than min_age stays, whatever max_age, --max-age and max_size say. "0" turns this off.
# # Linux with relatime records a read only about once a day, so a file that is read but never written may look older
# # than it is.
# min_age = "2h" # the default

# Example: add a custom target with native prune command
# [[target]]
# name = "brew"
# category = "pkg"
# os = "darwin"
# path = "~/Library/Caches/Homebrew"
# max_size = "2GiB"
# prune_cmd = ["brew", "cleanup", "--prune=30"]

# Built-in doctor checks can be disabled or tuned by name:
# [[check]]
# name = "journald"
# type = "journald"
# os = "linux"
# enabled = true

# Example: custom command check (fails with WARN when exit code != expect_exit)
# [[check]]
# name = "docker-build-cache"
# type = "command"
# cmd = ["docker", "info"]
# expect_exit = 0
# message = "docker daemon reachable"
# suggestion = "start docker daemon"
`
}
