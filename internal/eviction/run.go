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
	Exists(dir string) bool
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
		if err := r.refuse(t.Dir); err != nil {
			results = append(results, r.finish(Result{Target: t, Err: err}))
			continue
		}
		run := r.evictFiles
		if t.IsDirOnly {
			run = r.runNative
		}
		if result, ok := run(t, opts); ok {
			results = append(results, result)
		}
	}
	return results
}

// refuse returns an error for a directory in which a deletion would reach beyond a cache, or when it cannot tell.
func (r Runner) refuse(dir string) error {
	if len(r.Protected) == 0 {
		return errors.New("refused: the home directory is unknown")
	}
	if slices.ContainsFunc(r.Protected, func(home string) bool { return !path.IsAbs(home) }) {
		return errors.New("refused: $HOME is not an absolute path")
	}
	if !path.IsAbs(dir) {
		return fmt.Errorf("refused: %q is not an absolute path", dir)
	}
	if hasDotDot(dir) {
		return fmt.Errorf("refused: %q contains \"..\"", dir)
	}
	if root, err := r.Caches.Same(path.Clean(dir), "/"); err != nil {
		return fmt.Errorf("refused: %w", err)
	} else if root {
		return fmt.Errorf("refused: %q is the root directory", dir)
	}
	for _, home := range r.Protected {
		for at := path.Clean(home); at != "/"; at = path.Dir(at) {
			same, err := r.Caches.Same(path.Clean(dir), at)
			if err != nil {
				return fmt.Errorf("refused: %w", err)
			}
			if same {
				return fmt.Errorf("refused: %q is or contains the home directory %s", dir, home)
			}
		}
	}
	return nil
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

func (r Runner) evictFiles(t Target, opts Options) (Result, bool) {
	limits := Limits{MaxAge: cmp.Or(opts.MaxAge, t.MaxAge), MinAge: t.MinAge, MaxBytes: t.MaxBytes}
	outcome, err := r.Caches.Evict(path.Clean(t.Dir), limits, opts.DryRun)
	if err == nil && !outcome.Exists {
		return Result{}, false
	}
	result := Result{Target: t, Outcome: outcome, Err: err}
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

func (r Runner) runNative(t Target, opts Options) (Result, bool) {
	if len(t.PruneCmd) == 0 {
		return Result{}, false
	}
	if t.wipes() {
		bytes, exists, err := r.Caches.Size(path.Clean(t.Dir))
		if err != nil {
			return r.finish(Result{Target: t, Err: err}), true
		}
		if !exists || t.MaxBytes <= 0 || bytes <= t.MaxBytes {
			return Result{}, false
		}
	}
	if !r.Caches.Exists(path.Clean(t.Dir)) || !r.Commands.Installed(t.PruneCmd[0]) {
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

func (r Runner) finish(result Result) Result {
	r.Finished(result)
	return result
}
