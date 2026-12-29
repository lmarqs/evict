package cache

import (
	"errors"
	"os"
	"time"

	"github.com/alexrios/evict/internal/eviction"
)

// PruneInput configures an eviction pass for a single directory.
type PruneInput struct {
	Dir      string
	MaxAge   time.Duration
	MinAge   time.Duration // files used more recently stay; 0 means none
	MaxBytes int64
	// Allocated makes MaxBytes and the result count allocated disk space.
	Allocated bool
	DryRun    bool
	Now       time.Time
}

// PruneOutput summarizes files and bytes removed (or eligible in dry-run mode).
type PruneOutput = eviction.Outcome

// Prune scans a directory and deletes the files that eviction.Evict selects.
func Prune(in PruneInput) (PruneOutput, error) {
	scan, err := Scan(in.Dir)
	if err != nil {
		return PruneOutput{}, err
	}
	if !scan.Exists {
		return PruneOutput{Exists: false, DryRun: in.DryRun}, nil
	}

	if in.Allocated {
		scan = scan.Allocated()
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	remove := removeFile
	if in.DryRun {
		remove = nil
	}
	return eviction.Evict(scan.Files, scan.TotalBytes, eviction.Limits{MaxAge: in.MaxAge, MinAge: in.MinAge, MaxBytes: in.MaxBytes}, now, remove)
}

// removeFile deletes f unless it was used or replaced since the scan, which makes it eviction.ErrInUse.
func removeFile(f FileEntry) error {
	info, err := os.Lstat(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !lastAccessTime(info).Equal(f.LastAccess) {
		return eviction.ErrInUse
	}
	if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
