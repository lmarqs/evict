// Package cache measures directory usage and evicts stale files using age and LRU size limits.
package cache

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"

	"github.com/alexrios/evict/internal/eviction"
)

// FileEntry holds metadata needed for age-based and LRU size-based eviction.
type FileEntry = eviction.File

type fileID = eviction.FileID

// ScanResult summarizes a cache directory scan.
type ScanResult struct {
	Dir            string
	TotalBytes     int64
	AllocatedBytes int64 `json:"-"` // the disk space that TotalBytes takes
	Files          []FileEntry
	Exists         bool

	root string // the directory that Scan walked: Dir, or where it leads when it is itself a link
}

// Allocated returns a copy whose TotalBytes and file sizes are the allocated ones, for code that knows one size.
func (r ScanResult) Allocated() ScanResult {
	r.TotalBytes = r.AllocatedBytes
	r.Files = slices.Clone(r.Files)
	for i := range r.Files {
		r.Files[i].Size = r.Files[i].Allocated
	}
	return r
}

func (r *ScanResult) add(s sizes) {
	r.TotalBytes += s.apparent
	r.AllocatedBytes += s.allocated
}

// statBlockSize is the unit of a stat's block count, whatever the block size of the file system.
const statBlockSize = 512

// sizes are what a file holds and the disk space it takes, which compression and holes make smaller.
type sizes struct{ apparent, allocated int64 }

func sizesOf(info fs.FileInfo) sizes {
	return sizes{apparent: info.Size(), allocated: allocatedSize(info)}
}

func (s *sizes) add(o sizes) {
	s.apparent += o.apparent
	s.allocated += o.allocated
}

func (s *sizes) subtract(o sizes) {
	s.apparent -= o.apparent
	s.allocated -= o.allocated
}

// finish returns what a scan of r.Dir gives when its walk met errs: r, with an eviction.UnreadableError for the
// directories below that could not be read, or nothing but the error when the walk failed or could not read r.Dir itself.
func (r ScanResult) finish(errs []error) (ScanResult, error) {
	var failures []error
	reasons := map[string]error{} // of each directory that could not be read
	for _, err := range errs {
		if unreadable, ok := errors.AsType[eviction.UnreadableError](err); ok {
			reasons[unreadable.Dir] = unreadable.Err
		} else {
			failures = append(failures, err)
		}
	}
	if len(failures) > 0 {
		return ScanResult{}, errors.Join(failures...)
	}
	if reason, ok := reasons[r.root]; ok {
		return ScanResult{}, eviction.UnreadableError{Dir: r.Dir, Whole: true, Err: reason}
	}
	if len(reasons) == 0 {
		return r, nil
	}
	first := slices.Min(slices.Collect(maps.Keys(reasons)))
	return r, eviction.UnreadableError{Dir: first, More: len(reasons) - 1, Err: reasons[first]}
}

// readError is err, which reading dir or the metadata of a file in it gave: an eviction.UnreadableError of dir when the
// permission is missing.
func readError(dir string, err error) error {
	if errno, ok := errors.AsType[syscall.Errno](err); ok && errors.Is(errno, os.ErrPermission) {
		return eviction.UnreadableError{Dir: dir, Err: errno}
	}
	return err
}

// statError is err, which the stat of the cache dir gave.
func statError(dir string, err error) error {
	if unreadable, ok := errors.AsType[eviction.UnreadableError](readError(dir, err)); ok {
		unreadable.Whole = true
		return unreadable
	}
	return err
}

// ScanTotals computes Exists and hardlink-deduplicated TotalBytes for dir without
// allocating or retaining per-file FileEntry records. Its errors are those of Scan.
func ScanTotals(dir string) (ScanResult, error) {
	return scanTotalsFast(dir)
}

// ScanTotalsMany scans all dirs concurrently using a shared worker pool (on Linux)
// and returns per-directory results and errors aligned with dirs.
func ScanTotalsMany(dirs []string) ([]ScanResult, []error) {
	return scanTotalsManyFast(dirs)
}

func scanTotalsManyPortable(dirs []string) ([]ScanResult, []error) {
	results := make([]ScanResult, len(dirs))
	rootErrs := make([]error, len(dirs))
	type dirTask struct {
		rootIdx int
		dir     string
	}
	var queue []dirTask
	for i, dir := range dirs {
		results[i] = ScanResult{Dir: dir}
		info, err := os.Stat(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			rootErrs[i] = statError(dir, err)
			continue
		}
		if !info.IsDir() {
			rootErrs[i] = fmt.Errorf("not a directory: %s", dir)
			continue
		}
		root, err := walkRoot(dir)
		if err != nil {
			rootErrs[i] = err
			continue
		}
		results[i].Exists = true
		results[i].root = root
		queue = append(queue, dirTask{rootIdx: i, dir: root})
	}
	if len(queue) == 0 {
		return results, rootErrs
	}

	var (
		mu      sync.Mutex
		cond    = sync.NewCond(&mu)
		active  int
		done    bool
		seens   = make([]map[fileID]struct{}, len(dirs))
		errList = make([][]error, len(dirs))
	)
	for i := range dirs {
		seens[i] = make(map[fileID]struct{})
	}

	// Single bounded worker pool shared across all dirs (prevents len(dirs)*16 fd explosion).
	workers := max(1, min(runtime.GOMAXPROCS(0), 16))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			localSeen := make([]map[fileID]sizes, len(dirs))
			localBytes := make([]sizes, len(dirs))
			localErrs := make([][]error, len(dirs))
			for i := range dirs {
				localSeen[i] = make(map[fileID]sizes, 64)
			}
			var subdirs []dirTask

			for {
				mu.Lock()
				for len(queue) == 0 && !done {
					if active == 0 {
						done = true
						cond.Broadcast()
						break
					}
					cond.Wait()
				}
				if done {
					mu.Unlock()
					break
				}
				curTask := queue[len(queue)-1]
				queue = queue[:len(queue)-1]
				active++
				mu.Unlock()

				idx := curTask.rootIdx
				cur := curTask.dir
				subdirs = subdirs[:0]
				f, openErr := os.Open(cur)
				if openErr != nil {
					if !errors.Is(openErr, os.ErrNotExist) && !isTransientDirErr(openErr) {
						localErrs[idx] = append(localErrs[idx], readError(cur, openErr))
					}
				} else {
					entries, readErr := f.ReadDir(-1)
					_ = f.Close()
					if readErr != nil && !errors.Is(readErr, os.ErrNotExist) && !isTransientDirErr(readErr) {
						localErrs[idx] = append(localErrs[idx], readError(cur, readErr))
					}
					for _, d := range entries {
						if d.Type()&fs.ModeSymlink != 0 {
							continue
						}
						if d.IsDir() {
							subdirs = append(subdirs, dirTask{rootIdx: idx, dir: filepath.Join(cur, d.Name())})
							continue
						}
						fi, err := d.Info()
						if err != nil {
							if !errors.Is(err, os.ErrNotExist) {
								localErrs[idx] = append(localErrs[idx], readError(cur, err))
							}
							continue
						}
						if !fi.Mode().IsRegular() {
							continue
						}
						if id, hardlinked, _ := getHardlinkID(fi); hardlinked {
							if _, dup := localSeen[idx][id]; !dup {
								localSeen[idx][id] = sizesOf(fi)
								localBytes[idx].add(sizesOf(fi))
							}
						} else {
							localBytes[idx].add(sizesOf(fi))
						}
					}
				}

				mu.Lock()
				if len(subdirs) > 0 {
					queue = append(queue, subdirs...)
					if len(subdirs) == 1 {
						cond.Signal()
					} else {
						cond.Broadcast()
					}
				}
				active--
				if len(queue) == 0 && active == 0 {
					done = true
					cond.Broadcast()
				}
				mu.Unlock()
			}

			mu.Lock()
			for i := range dirs {
				total := localBytes[i]
				for id, sz := range localSeen[i] {
					if _, dup := seens[i][id]; dup {
						total.subtract(sz)
					} else {
						seens[i][id] = struct{}{}
					}
				}
				results[i].add(total)
				if len(localErrs[i]) > 0 {
					errList[i] = append(errList[i], localErrs[i]...)
				}
			}
			mu.Unlock()
		})
	}

	wg.Wait()
	for i := range dirs {
		if rootErrs[i] != nil {
			continue
		}
		results[i], rootErrs[i] = results[i].finish(errList[i])
	}
	return results, rootErrs
}

// Scan walks dir and records all regular files with their size and last-access timestamp.
// Missing directories return Exists=false with a nil error. When only directories below dir cannot be read, the result
// has everything else and comes with an eviction.UnreadableError; with any other error it is empty.
func Scan(dir string) (ScanResult, error) {
	if res, err, ok := scanFullFast(dir); ok {
		return res, err
	}
	return scanPortable(dir)
}

// walkRoot returns the path of the directory that dir leads to, without links, so that a link that changes after the scan
// does not lead the deletion elsewhere.
func walkRoot(dir string) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", dir, err)
	}
	return root, nil
}

// scanPortable is Scan where no scanner is written for the system.
func scanPortable(dir string) (ScanResult, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ScanResult{Dir: dir, Exists: false}, nil
		}
		return ScanResult{}, statError(dir, err)
	}
	if !info.IsDir() {
		return ScanResult{}, fmt.Errorf("not a directory: %s", dir)
	}

	root, err := walkRoot(dir)
	if err != nil {
		return ScanResult{}, err
	}

	res := ScanResult{Dir: dir, Exists: true, root: root}
	seen := make(map[fileID]struct{})
	var unreadable []error
	// skip returns the errors that end the walk.
	skip := func(dir string, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		err = readError(dir, err)
		if _, ok := errors.AsType[eviction.UnreadableError](err); !ok {
			return err
		}
		unreadable = append(unreadable, err)
		return nil
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return skip(path, walkErr)
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return skip(filepath.Dir(path), err)
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		size := sizesOf(fi)
		id, hardlinked, links := getHardlinkID(fi)
		if hardlinked {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				res.add(size)
			}
		} else {
			res.add(size)
		}
		res.Files = append(res.Files, FileEntry{
			Path:       path,
			Size:       size.apparent,
			Allocated:  size.allocated,
			LastAccess: lastAccessTime(fi),
			ID:         id,
			HasID:      hardlinked,
			Links:      links,
		})
		return nil
	})
	if err != nil {
		return ScanResult{}, err
	}
	return res.finish(unreadable)
}

// scanTotalsPortable computes hardlink-deduplicated totals in parallel using unsorted
// ReadDir(-1) calls without retaining FileEntry slices. Used on non-Linux platforms.
func scanTotalsPortable(dir string) (ScanResult, error) {
	res, errs := scanTotalsManyPortable([]string{dir})
	return res[0], errs[0]
}
