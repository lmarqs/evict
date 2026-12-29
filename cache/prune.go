package cache

import (
	"errors"
	"os"
	"path/filepath"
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

// Prune scans a directory and deletes the files that eviction.Evict selects. When only a part of it can be read, the
// output covers that part and comes with an eviction.UnreadableError.
func Prune(in PruneInput) (PruneOutput, error) {
	scan, scanErr := Scan(in.Dir)
	if scanErr != nil && !scan.Exists {
		return PruneOutput{}, scanErr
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
	var remove func(FileEntry) error
	if !in.DryRun {
		var d deleter
		if len(scan.Files) > 0 { // none in a directory that disappeared during the scan, which would not open here either
			var err error
			if d, err = openDeleter(scan.root); err != nil {
				return PruneOutput{}, err
			}
			defer d.close()
		}
		remove = d.remove
	}
	out, err := eviction.Evict(scan.Files, scan.TotalBytes, eviction.Limits{MaxAge: in.MaxAge, MinAge: in.MinAge, MaxBytes: in.MaxBytes}, now, remove)
	return out, errors.Join(scanErr, err)
}

// deleter deletes files below one directory. A link that took the place of a directory since the scan cannot lead it
// outside.
type deleter struct {
	dir     string
	root    *os.Root
	outside error // what root returns for a path that leaves it, which os does not export
}

// openDeleter takes the directory that a scan walked.
func openDeleter(dir string) (deleter, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return deleter{}, err
	}
	_, err = root.Lstat("..")
	return deleter{dir: dir, root: root, outside: errors.Unwrap(err)}, nil
}

func (d deleter) close() { _ = d.root.Close() }

// remove deletes f unless it was used or replaced since the scan, which makes it eviction.ErrInUse.
func (d deleter) remove(f FileEntry) error {
	name, err := filepath.Rel(d.dir, f.Path)
	if err != nil {
		return err
	}
	info, err := d.root.Lstat(name)
	if err != nil {
		return d.failure("lstat", f.Path, err)
	}
	if !info.Mode().IsRegular() || !lastAccessTime(info).Equal(f.LastAccess) {
		return eviction.ErrInUse
	}
	if id, _, _ := getHardlinkID(info); f.ID != (fileID{}) && id != f.ID {
		return eviction.ErrInUse
	}
	if err := d.root.Remove(name); err != nil {
		return d.failure("remove", f.Path, err)
	}
	return nil
}

// failure is nil for a file that is already gone. Any other error names the whole path, where root knows a relative one.
func (d deleter) failure(op, path string, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if errors.Is(err, d.outside) {
		return eviction.ErrInUse
	}
	return &os.PathError{Op: op, Path: path, Err: errors.Unwrap(err)}
}
