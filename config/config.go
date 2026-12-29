// Package config loads and writes the TOML configuration: the targets and doctor checks that evict works on.
package config

import (
	"errors"
	"fmt"
	"maps"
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
	Size    string         `toml:"size,omitempty"` // "apparent" (default) or "allocated"
	Targets []TargetConfig `toml:"target,omitempty"`
	Checks  []CheckConfig  `toml:"check,omitempty"`
}

// TargetConfig declares a cache eviction target.
type TargetConfig struct {
	Name     string   `toml:"name,omitempty"`
	Category string   `toml:"category,omitempty"`
	Path     string   `toml:"path,omitempty"`
	OS       string   `toml:"os,omitempty"` // optional: "linux" | "darwin"
	MaxAge   string   `toml:"max_age,omitempty"`
	MinAge   string   `toml:"min_age,omitempty"`
	MaxSize  string   `toml:"max_size,omitempty"`
	PruneCmd []string `toml:"prune_cmd,omitempty"`
	PruneEnv Env      `toml:"prune_env,omitempty"` // variables for prune_cmd
	Note     string   `toml:"note,omitempty"`
	Disabled bool     `toml:"disabled,omitempty"`
}

// CheckConfig declares a doctor diagnostic check.
type CheckConfig struct {
	Name       string   `toml:"name,omitempty"`
	Type       string   `toml:"type,omitempty"` // "journald" | "docker" | "env" | "command"
	OS         string   `toml:"os,omitempty"`   // optional: "linux" | "darwin"
	Enabled    *bool    `toml:"enabled,omitempty"`
	Var        string   `toml:"var,omitempty"`         // for type="env"
	Cmd        []string `toml:"cmd,omitempty"`         // for type="command"
	ExpectExit *int     `toml:"expect_exit,omitempty"` // for type="command" (default 0)
	Message    string   `toml:"message,omitempty"`
	Suggestion string   `toml:"suggestion,omitempty"`
}

// Resolved holds the configured targets and checks ready for execution.
type Resolved struct {
	ConfigPath string
	Targets    []paths.Target
	Checks     []CheckConfig
	Allocated  bool // sizes and limits count allocated disk space

	files map[string]string // the file that lists each entry, such as `target "npm"`, for errors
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

// Load reads configPath or, when that is empty, adds up the *.toml files of the default config directory
// (~/.config/evict on Linux): config.toml first, then the others in lexical order. Having no file to read is an error.
func Load(configPath string) (Resolved, error) {
	if configPath != "" {
		return LoadFiles([]string{configPath})
	}
	configPath = DefaultPath()
	if configPath == "" {
		return Resolved{}, errors.New("no configuration: $HOME is not set, so its place is unknown; pass --config")
	}
	files, err := discoverConfigFiles(filepath.Dir(configPath), filepath.Base(configPath))
	if err != nil {
		return Resolved{}, err
	}
	if len(files) == 0 {
		return Resolved{}, fmt.Errorf("no configuration at %s; \"evict init\" writes one", configPath)
	}
	return LoadFiles(files)
}

// LoadFiles adds up the targets and checks that the TOML files list. A size in a later file wins.
func LoadFiles(files []string) (Resolved, error) {
	var res Resolved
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

// Parse decodes TOML bytes into the targets and checks that they list.
func Parse(data []byte, sourcePath string) (Resolved, error) {
	return ParseInto(Resolved{}, data, sourcePath)
}

// ParseInto decodes TOML bytes and adds the targets and checks that they list to base. An entry of base that they repeat
// or overlap is an error.
func ParseInto(base Resolved, data []byte, sourcePath string) (Resolved, error) {
	var cfg File
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return Resolved{}, fmt.Errorf("parse %s: %w", sourcePath, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		err := fmt.Errorf("parse %s: unknown config key(s): %v", sourcePath, undecoded)
		if slices.ContainsFunc(undecoded, func(key toml.Key) bool { return key.String() == "mode" }) {
			err = fmt.Errorf("%w; delete the mode line and list every cache you want trimmed: %s", err, initHint)
		}
		return Resolved{}, err
	}
	res, err := base.add(cfg, sourcePath)
	if err != nil {
		return Resolved{}, fmt.Errorf("parse %s: %w", sourcePath, err)
	}
	return res, nil
}

// initHint is for a file that relied on the built-in caches.
const initHint = `"evict init --config FILE" writes a file with all built-in caches and their paths to copy from`

// add returns r with the entries of cfg, which sourcePath holds.
func (r Resolved) add(cfg File, sourcePath string) (Resolved, error) {
	out := Resolved{
		ConfigPath: sourcePath,
		Targets:    slices.Clone(r.Targets),
		Checks:     slices.Clone(r.Checks),
		Allocated:  r.Allocated,
		files:      map[string]string{},
	}
	maps.Copy(out.files, r.files)

	switch strings.ToLower(strings.TrimSpace(cfg.Size)) {
	case "":
	case "apparent":
		out.Allocated = false
	case "allocated":
		out.Allocated = true
	default:
		return Resolved{}, fmt.Errorf("invalid size %q (expected \"apparent\" or \"allocated\")", cfg.Size)
	}
	for _, tc := range cfg.Targets {
		if tc.Disabled || isForOtherOS(tc.OS) {
			continue
		}
		if err := out.addTarget(tc, sourcePath); err != nil {
			return Resolved{}, err
		}
	}
	for _, cc := range cfg.Checks {
		if isForOtherOS(cc.OS) {
			continue
		}
		if err := out.addCheck(cc, sourcePath); err != nil {
			return Resolved{}, err
		}
	}
	return out, nil
}

func isForOtherOS(name string) bool {
	return name != "" && !strings.EqualFold(name, runtime.GOOS)
}

func (r *Resolved) addTarget(tc TargetConfig, sourcePath string) error {
	t, err := newTarget(tc)
	if err != nil {
		return err
	}
	entry := targetEntry(t.Name)
	for _, earlier := range r.Targets {
		if earlier.Name == t.Name {
			return r.repeated(entry, sourcePath)
		}
		// Trimming the outer directory would delete files of the inner one, also while that is under its own limit.
		if contains(earlier.Dir, t.Dir) || contains(t.Dir, earlier.Dir) {
			other := targetEntry(earlier.Name)
			err := fmt.Errorf("%s (%s) overlaps %s (%s)", entry, t.Dir, other, earlier.Dir)
			if file := r.files[other]; file != sourcePath && file != "" {
				err = fmt.Errorf("%w in %s", err, file)
			}
			return err
		}
	}
	r.Targets = append(r.Targets, t)
	r.files[entry] = sourcePath
	return nil
}

func (r *Resolved) addCheck(cc CheckConfig, sourcePath string) error {
	cc.Name = strings.TrimSpace(cc.Name)
	if cc.Name == "" {
		return errors.New("check missing required field \"name\"")
	}
	entry := fmt.Sprintf("check %q", cc.Name)
	switch cc.Type {
	case "journald", "docker", "env", "command":
	case "":
		return fmt.Errorf("%s missing required field \"type\"", entry)
	default:
		return fmt.Errorf("%s has unsupported type %q", entry, cc.Type)
	}
	if slices.ContainsFunc(r.Checks, func(earlier CheckConfig) bool { return earlier.Name == cc.Name }) {
		return r.repeated(entry, sourcePath)
	}
	if cc.Enabled == nil {
		cc.Enabled = new(true)
	}
	r.Checks = append(r.Checks, cc)
	r.files[entry] = sourcePath
	return nil
}

// repeated is the error for an entry of sourcePath whose name is taken.
func (r *Resolved) repeated(entry, sourcePath string) error {
	if file := r.files[entry]; file != sourcePath && file != "" {
		return fmt.Errorf("%s is already in %s", entry, file)
	}
	return fmt.Errorf("%s is listed twice", entry)
}

// targetEntry names a target in errors and in Resolved.files.
func targetEntry(name string) string { return fmt.Sprintf("target %q", name) }

func newTarget(tc TargetConfig) (paths.Target, error) {
	t := paths.Target{
		Name:      strings.TrimSpace(tc.Name),
		Category:  tc.Category,
		MinAge:    eviction.DefaultMinAge,
		PruneCmd:  tc.PruneCmd,
		PruneEnv:  tc.PruneEnv,
		Note:      tc.Note,
		IsDirOnly: len(tc.PruneCmd) > 0,
	}
	if t.Name == "" {
		return paths.Target{}, errors.New("target missing required field \"name\"")
	}
	fail := func(field string, err error) (paths.Target, error) {
		return paths.Target{}, fmt.Errorf("%s %s: %w", targetEntry(t.Name), field, err)
	}
	if tc.Path == "" {
		return paths.Target{}, fmt.Errorf("%s missing required field \"path\"; %s", targetEntry(t.Name), initHint)
	}
	if tc.PruneEnv != nil && !t.IsDirOnly {
		return paths.Target{}, fmt.Errorf("%s has prune_env without prune_cmd", targetEntry(t.Name))
	}
	err := tc.PruneEnv.check()
	if err != nil {
		return fail("prune_env", err)
	}
	if t.Dir, err = expandPath(tc.Path); err != nil {
		return fail("path", err)
	}
	if tc.MaxAge != "" {
		if t.MaxAge, err = ParseDuration(tc.MaxAge); err != nil {
			return fail("max_age", err)
		}
	}
	if tc.MinAge != "" {
		if t.MinAge, err = ParseDuration(tc.MinAge); err != nil {
			return fail("min_age", err)
		}
	}
	if tc.MaxSize != "" {
		if t.MaxBytes, err = parseMaxSize(tc.MaxSize); err != nil {
			return fail("max_size", err)
		}
	}
	return t, nil
}

// contains reports whether inner is outer or below it, going by the paths alone.
func contains(outer, inner string) bool {
	rel, err := filepath.Rel(outer, inner)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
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
