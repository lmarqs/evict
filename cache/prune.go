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
	MaxBytes int64
	DryRun   bool
	Now      time.Time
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

	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	remove := removeFile
	if in.DryRun {
		remove = nil
	}
	return eviction.Evict(scan.Files, scan.TotalBytes, eviction.Limits{MaxAge: in.MaxAge, MaxBytes: in.MaxBytes}, now, remove)
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
