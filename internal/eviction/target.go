// Package eviction decides which caches to trim and which of their files to delete. It does no I/O: the caller hands it
// what reaches the disk, the native commands and the size index.
package eviction

import (
	"slices"
	"time"
)

// DefaultMinAge is the MinAge of the built-in targets, and of a configured one that sets none.
const DefaultMinAge = 2 * time.Hour

// Target describes a single cache directory managed by evict.
type Target struct {
	Name      string
	Category  string
	Dir       string
	MaxAge    time.Duration
	MinAge    time.Duration // files used more recently are never deleted; 0 means none
	MaxBytes  int64
	PruneCmd  []string          // optional native prune command (e.g. uv cache prune)
	PruneEnv  map[string]string // variables that PruneCmd gets over those of evict
	Note      string
	IsDirOnly bool // true if Dir is inspected/reported but not file-evicted directly
}

// IsNative reports whether a command of the target trims it, instead of evict.
func (t Target) IsNative() bool { return t.IsDirOnly && len(t.PruneCmd) > 0 }

// OverLimit reports whether a cache of this size is over MaxBytes, which is no limit when it is 0.
func (t Target) OverLimit(bytes int64) bool { return t.MaxBytes > 0 && bytes > t.MaxBytes }

// wipes reports whether the target's native command empties the whole cache, so that it may run only over MaxBytes.
func (t Target) wipes() bool {
	return slices.Equal(t.PruneCmd, []string{"go", "clean", "-modcache"})
}
