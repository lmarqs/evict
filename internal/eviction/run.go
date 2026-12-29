package eviction

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"slices"
	"time"
)

// Caches reaches the cache directories.
type Caches interface {
	// Resolve returns the path of dir without symbolic links. A missing directory is exists=false, without an error.
	Resolve(dir string) (real string, exists bool, err error)
	// Check returns an error for a path that leads to something else than a directory, or to one that cannot be read. A
	// missing directory is exists=false, without an error.
	Check(dir string) (exists bool, err error)
	// Same reports whether a and b lead to the same directory, whatever their spelling and links. A missing one is the
	// same as none; any other failure to look at them is an error.
	Same(a, b string) (bool, error)
	// Size reports a missing directory as exists=false, without an error.
	Size(dir string) (bytes int64, exists bool, err error)
	// Evict applies limits to the files in dir. A missing directory gives an Outcome that does not exist.
	Evict(dir string, limits Limits, dryRun bool) (Outcome, error)
}

// Commands runs the native prune commands.
type Commands interface {
	Installed(name string) bool
	Run(command []string) error
}

// Index remembers the size of each cache between runs.
type Index interface {
	Record(dir string, bytes int64)
	Forget(dir string)
}

// Runner applies each target's limits, through its native command when it has one.
type Runner struct {
	Caches   Caches
	Commands Commands
	Index    Index
	// Protected holds the home directories. A target that is or contains one is refused, as / always is. Every target is
	// refused when there is none, or when one is not absolute, which only $HOME can be.
	Protected []string
	// Started is told of a native command before it runs, or in a dry run instead of running it.
	Started func(Result)
	// Finished is told of each result that Run also returns, except a native command's dry run.
	Finished func(Result)
}

// Options change one run.
type Options struct {
	DryRun bool
	MaxAge time.Duration // replaces every target's own, unless zero
}

// Result says what a run did to one target.
type Result struct {
	Target  Target
	Command []string // the native command that ran, or would run
	Outcome Outcome  // of evicting files; empty for a native target
	Err     error
}

// Run goes through targets in order and leaves out those with nothing to do: a missing directory, a native command that
// is not installed, or one that wipes a cache still under its limit. A dangerous directory gives an error, in a dry run
// too. One target's failure does not stop the next.
func (r Runner) Run(targets []Target, opts Options) []Result {
	results := []Result{}
	for _, t := range targets {
		dir, exists, err := r.resolve(t.Dir)
		if err != nil {
			results = append(results, r.finish(Result{Target: t, Err: err}))
			continue
		}
		if !exists {
			continue
		}
		run := r.evictFiles
		if t.IsDirOnly {
			run = r.runNative
		}
		if result, ok := run(t, dir, opts); ok {
			results = append(results, result)
		}
	}
	return results
}

// Check returns the error for which Run would leave the target's directory alone, for a caller that starts a command
// itself. A missing directory gives none.
func (r Runner) Check(t Target) error {
	dir, exists, err := r.resolve(t.Dir)
	if err != nil || !exists {
		return err
	}
	_, err = r.Caches.Check(dir)
	return asConfigured(err, t.Dir)
}

// resolve is resolveSafe, with an error that says that evict refuses the directory.
func (r Runner) resolve(dir string) (real string, exists bool, err error) {
	real, exists, err = r.resolveSafe(dir)
	if err != nil {
		return "", false, fmt.Errorf("refused: %w", err)
	}
	return real, exists, nil
}

// resolveSafe returns the real path of a directory, the only one to use after the check: a link in dir may change at any
// time. It returns an error where a deletion would reach beyond a cache, or when it cannot tell.
func (r Runner) resolveSafe(dir string) (real string, exists bool, err error) {
	if len(r.Protected) == 0 {
		return "", false, errors.New("the home directory is unknown")
	}
	if slices.ContainsFunc(r.Protected, func(home string) bool { return !path.IsAbs(home) }) {
		return "", false, errors.New("$HOME is not an absolute path")
	}
	if !path.IsAbs(dir) {
		return "", false, fmt.Errorf("%q is not an absolute path", dir)
	}
	if hasDotDot(dir) {
		return "", false, fmt.Errorf("%q contains \"..\"", dir)
	}
	real, exists, err = r.Caches.Resolve(dir)
	if err != nil || !exists {
		return "", false, err
	}
	if root, err := r.Caches.Same(real, "/"); err != nil {
		return "", false, err
	} else if root {
		return "", false, fmt.Errorf("%q is the root directory", dir)
	}
	for _, home := range r.Protected {
		for at := path.Clean(home); at != "/"; at = path.Dir(at) {
			same, err := r.Caches.Same(real, at)
			if err != nil {
				return "", false, err
			}
			if same {
				return "", false, fmt.Errorf("%q is or contains the home directory %s", dir, home)
			}
		}
	}
	return real, true, nil
}

// hasDotDot finds the element that path.Clean and the kernel resolve differently after a symbolic link.
func hasDotDot(dir string) bool {
	for dir != "" {
		parent, last := path.Split(dir)
		if last == ".." {
			return true
		}
		if parent == "" {
			return false
		}
		dir = parent[:len(parent)-1]
	}
	return false
}

func (r Runner) evictFiles(t Target, dir string, opts Options) (Result, bool) {
	limits := Limits{MaxAge: cmp.Or(opts.MaxAge, t.MaxAge), MinAge: t.MinAge, MaxBytes: t.MaxBytes}
	outcome, err := r.Caches.Evict(dir, limits, opts.DryRun)
	if err == nil && !outcome.Exists {
		return Result{}, false
	}
	result := Result{Target: t, Outcome: outcome, Err: asConfigured(err, t.Dir)}
	if err != nil {
		r.finish(result)
		if !opts.DryRun {
			r.Index.Forget(t.Dir)
		}
		return result, true
	}
	if !opts.DryRun {
		r.Index.Record(t.Dir, outcome.AfterBytes)
	}
	return r.finish(result), true
}

func (r Runner) runNative(t Target, dir string, opts Options) (Result, bool) {
	if len(t.PruneCmd) == 0 {
		return Result{}, false
	}
	if exists, err := r.Caches.Check(dir); err != nil {
		return r.finish(Result{Target: t, Err: asConfigured(err, t.Dir)}), true
	} else if !exists {
		return Result{}, false
	}
	if t.wipes() {
		bytes, exists, err := r.Caches.Size(dir)
		if err != nil {
			return r.finish(Result{Target: t, Err: asConfigured(err, t.Dir)}), true
		}
		if !exists || t.MaxBytes <= 0 || bytes <= t.MaxBytes {
			return Result{}, false
		}
	}
	if !r.Commands.Installed(t.PruneCmd[0]) {
		return Result{}, false
	}

	result := Result{Target: t, Command: t.PruneCmd}
	r.Started(result)
	if opts.DryRun {
		return result, true
	}
	if result.Err = r.Commands.Run(t.PruneCmd); result.Err != nil {
		r.finish(result)
		r.Index.Forget(t.Dir)
		return result, true
	}
	r.Index.Forget(t.Dir)
	return r.finish(result), true
}

// asConfigured makes an error about a whole directory name dir, not the real path that Caches got.
func asConfigured(err error, dir string) error {
	if errors.Is(err, ErrNotDirectory) {
		return fmt.Errorf("%w: %s", ErrNotDirectory, dir)
	}
	return err
}

func (r Runner) finish(result Result) Result {
	r.Finished(result)
	return result
}
