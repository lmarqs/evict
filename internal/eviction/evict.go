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
	Allocated  int64 `json:"-"` // the disk space it takes, where Size is what it holds
	LastAccess time.Time
	ID         FileID `json:"-"` // which file it is; zero when unknown
	HasID      bool   `json:"-"` // true if the file has other hardlinks, which share ID
	Links      uint64 `json:"-"` // all hardlinks of the file, also those outside the cache; 0 when unknown
}

// ErrInUse is what a remove function returns for a file that changed since it was listed.
var ErrInUse = errors.New("in use")

// ErrNotDirectory is what Caches returns for a path that leads to something else, such as a file.
var ErrNotDirectory = errors.New("not a directory")

// Limits says how old a cache's files and how large the whole cache may get. Zero means no limit.
type Limits struct {
	MaxAge   time.Duration
	MinAge   time.Duration // a file used more recently stays, whatever the other limits say
	MaxBytes int64
}

// Outcome summarizes files and bytes removed (or eligible in a dry run).
type Outcome struct {
	Exists         bool
	BeforeBytes    int64
	AfterBytes     int64 // the size of the cache afterwards
	ReclaimedBytes int64 // less than BeforeBytes - AfterBytes when a removed file still has a link outside the cache
	RemovedFiles   int
	DryRun         bool
}

// Evict removes files older than MaxAge first, then least-recently-used files until the total is at or below MaxBytes.
// It sorts files in place. A nil remove makes it a dry run. A file that remove fails on still counts toward the total;
// ErrInUse is not a failure.
func Evict(files []File, total int64, limits Limits, now time.Time, remove func(File) error) (Outcome, error) {
	// Only sort when LRU size-cap eviction is active; age-only eviction is order-independent.
	if limits.MaxBytes > 0 {
		slices.SortFunc(files, func(a, b File) int {
			if c := a.LastAccess.Compare(b.LastAccess); c != 0 {
				return c
			}
			return cmp.Compare(a.Path, b.Path)
		})
	}

	// Track each file's links, given and left, only when at least one entry may be hardlinked.
	type linkCount struct{ given, left uint64 }
	var linkCounts map[FileID]linkCount
	for _, f := range files {
		if f.HasID {
			if linkCounts == nil {
				linkCounts = make(map[FileID]linkCount)
			}
			count := linkCounts[f.ID]
			linkCounts[f.ID] = linkCount{given: count.given + 1, left: count.left + 1}
		}
	}

	hasCutoff := limits.MaxAge > 0
	var cutoff time.Time
	if hasCutoff {
		cutoff = now.Add(-limits.MaxAge)
	}

	remaining := total
	var reclaimed int64
	var errs []error
	var removed int

	for _, f := range files {
		if limits.MinAge > 0 && now.Sub(f.LastAccess) < limits.MinAge {
			continue
		}
		tooOld := hasCutoff && f.LastAccess.Before(cutoff)
		overCap := limits.MaxBytes > 0 && remaining > limits.MaxBytes
		if !tooOld && !overCap {
			continue
		}
		if remove != nil {
			err := remove(f)
			if errors.Is(err, ErrInUse) {
				continue
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
		}
		removed++
		if f.HasID {
			count := linkCounts[f.ID]
			count.left--
			linkCounts[f.ID] = count
			if count.left > 0 {
				continue
			}
			if f.Links > count.given {
				remaining -= f.Size
				continue
			}
		}
		remaining -= f.Size
		reclaimed += f.Size
	}

	return Outcome{
		Exists:         true,
		BeforeBytes:    total,
		AfterBytes:     remaining,
		ReclaimedBytes: reclaimed,
		RemovedFiles:   removed,
		DryRun:         remove == nil,
	}, errors.Join(errs...)
}
