// Package eviction decides which caches to trim and which of their files to delete. It does no I/O: the caller hands it
// what reaches the disk, the native commands and the size index.
package eviction

import (
	"slices"
	"time"
)

// Target describes a single cache directory managed by evict.
type Target struct {
	Name      string
	Category  string
	Dir       string
	MaxAge    time.Duration
	MaxBytes  int64
	PruneCmd  []string // optional native prune command (e.g. uv cache prune)
	Note      string
	IsDirOnly bool // true if Dir is inspected/reported but not file-evicted directly
}

// wipes reports whether the target's native command empties the whole cache, so that it may run only over MaxBytes.
func (t Target) wipes() bool {
	return slices.Equal(t.PruneCmd, []string{"go", "clean", "-modcache"})
}
