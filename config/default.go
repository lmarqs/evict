package config

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/alexrios/evict/paths"
)

const headerComment = `# What evict works on: a cache or check that is not listed in this directory does not exist for it.
#
# "evict init" wrote the built-in caches and checks here, with the paths that the environment gave at that moment. When a
# cache moves, change its path, also where prune_cmd repeats it. Delete an entry that you do not want.
#
# evict reads this file first and then the other *.toml files of the directory, and works through the entries in this
# order. No entry replaces another, also not one of the same name. With --config, evict reads one file alone.

# What sizes and max_size count: "apparent" is what the files hold, "allocated" the disk blocks they take, after
# compression. Use "allocated" when a quota or a full disk is the reason to trim.
`

const targetsComment = `
# Each [[target]] is a cache:
#   path       ~ and $VARIABLE work here. Write $$ for a dollar sign.
#   max_age    Delete the files that nothing used for this long, such as "30d" or "12h". Without it, age does not matter.
#   min_age    Keep the files used more recently, whatever max_age, --max-age and max_size say. Without it, none are
#              kept for that. Linux with relatime records a read only about once a day, so a file that is read but never
#              written may look older than it is.
#   max_size   Delete the least recently used files over this size, such as "5GiB". A number without a unit counts bytes.
#              Without the line, or with "0", there is no limit.
#   prune_cmd  Run this command instead of deleting files, such as ["brew", "cleanup", "--prune=30"].
#              It runs when the cache is over max_size, or on each run without a max_size.
#              It cleans the directory that the tool chooses, whatever path says, so name that directory to the tool: as an
#              argument, or as a variable with ["env", "NAME=value", ...]. $ and ~ mean nothing here.
#   category, note   Text for you.
#   os         Use the entry only on "linux" or only on "darwin".
#   disabled   true ignores the entry.

`

const checksComment = `
# Each [[check]] is something that "evict doctor" looks at. enabled = false turns one off. Besides the types below there
# are "env", which warns when the environment variable var is not set, and "command":
#   [[check]]
#   name = "docker-daemon"
#   type = "command"
#   cmd = ["docker", "info"]
#   expect_exit = 0
#   message = "docker daemon reachable"
#   suggestion = "start the docker daemon"

`

// DefaultTOML returns a configuration file that lists the built-in targets, with their paths in the current environment,
// and the built-in checks. It returns an error for a path that TOML cannot hold.
func DefaultTOML() (string, error) {
	var targets []TargetConfig
	for _, t := range paths.DefaultTargets() {
		if !utf8.ValidString(t.Dir) {
			return "", fmt.Errorf("target %q path: %q is not valid UTF-8", t.Name, t.Dir)
		}
		targets = append(targets, newTargetConfig(t))
	}

	var out strings.Builder
	for _, part := range []struct {
		comment string
		entries File
	}{
		{headerComment, File{Size: "apparent"}},
		{targetsComment, File{Targets: targets}},
		{checksComment, File{Checks: DefaultChecks()}},
	} {
		out.WriteString(part.comment)
		enc := toml.NewEncoder(&out)
		enc.Indent = ""
		if err := enc.Encode(part.entries); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

func newTargetConfig(t paths.Target) TargetConfig {
	c := TargetConfig{
		Name:     t.Name,
		Category: t.Category,
		Path:     strings.ReplaceAll(t.Dir, "$", "$$"),
		MinAge:   formatDuration(t.MinAge),
		PruneCmd: t.PruneCmd,
		Note:     t.Note,
	}
	if t.MaxAge > 0 {
		c.MaxAge = formatDuration(t.MaxAge)
	}
	if t.MaxBytes > 0 {
		c.MaxSize = formatSize(t.MaxBytes)
	}
	return c
}

// formatDuration is the inverse of ParseDuration.
func formatDuration(d time.Duration) string {
	const day = 24 * time.Hour
	switch {
	case d >= day && d%day == 0:
		return fmt.Sprintf("%dd", d/day)
	case d > 0 && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	default:
		return d.String()
	}
}

// formatSize is the inverse of ParseBytes.
func formatSize(bytes int64) string {
	if bytes%paths.GiB == 0 {
		return fmt.Sprintf("%dGiB", bytes/paths.GiB)
	}
	return fmt.Sprintf("%dB", bytes)
}
