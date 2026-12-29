package eviction

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

// FileID tells which paths are hardlinks to the same file.
type FileID struct {
	Dev uint64
	Ino uint64
}

// File holds metadata needed for age-based and LRU size-based eviction.
type File struct {
	Path       string
	Size       int64
	LastAccess time.Time
	ID         FileID `json:"-"`
	HasID      bool   `json:"-"` // true if the file may have other hardlinks, which share ID
}

// Limits says how old a cache's files and how large the whole cache may get. Zero means no limit.
type Limits struct {
	MaxAge   time.Duration
	MaxBytes int64
}

// Outcome summarizes files and bytes removed (or eligible in a dry run).
type Outcome struct {
	Exists         bool
	BeforeBytes    int64
	AfterBytes     int64
	ReclaimedBytes int64
	RemovedFiles   int
	DryRun         bool
}

// Evict removes files older than MaxAge first, then least-recently-used files until the total is at or below MaxBytes.
// It sorts files in place. A nil remove makes it a dry run. A file that remove fails on still counts toward the total.
func Evict(files []File, total int64, limits Limits, now time.Time, remove func(path string) error) (Outcome, error) {
	// Only sort when LRU size-cap eviction is active; age-only eviction is order-independent.
	if limits.MaxBytes > 0 {
		slices.SortFunc(files, func(a, b File) int {
			if c := a.LastAccess.Compare(b.LastAccess); c != 0 {
				return c
			}
			return cmp.Compare(a.Path, b.Path)
		})
	}

	// Track per-inode link counts only when at least one entry may be hardlinked.
	var linkCounts map[FileID]int
	for _, f := range files {
		if f.HasID {
			if linkCounts == nil {
				linkCounts = make(map[FileID]int)
			}
			linkCounts[f.ID]++
		}
	}

	hasCutoff := limits.MaxAge > 0
	var cutoff time.Time
	if hasCutoff {
		cutoff = now.Add(-limits.MaxAge)
	}

	remaining := total
	var errs []error
	var removed int

	for _, f := range files {
		tooOld := hasCutoff && f.LastAccess.Before(cutoff)
		overCap := limits.MaxBytes > 0 && remaining > limits.MaxBytes
		if !tooOld && !overCap {
			continue
		}
		if remove != nil {
			if err := remove(f.Path); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if f.HasID {
			linkCounts[f.ID]--
			if linkCounts[f.ID] == 0 {
				remaining -= f.Size
			}
		} else {
			remaining -= f.Size
		}
		removed++
	}

	return Outcome{
		Exists:         true,
		BeforeBytes:    total,
		AfterBytes:     remaining,
		ReclaimedBytes: total - remaining,
		RemovedFiles:   removed,
		DryRun:         remove == nil,
	}, errors.Join(errs...)
}
