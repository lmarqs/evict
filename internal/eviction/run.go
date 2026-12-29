package eviction

import (
	"cmp"
	"errors"
	"time"
)

// Caches reaches the cache directories.
type Caches interface {
	// Size reports a missing directory as exists=false, without an error. With an UnreadableError, bytes is what it could
	// measure.
	Size(dir string) (bytes int64, exists bool, err error)
	// Evict applies limits to the files in dir. A missing directory gives an Outcome that does not exist. An
	// UnreadableError comes with the Outcome of the files that it could see.
	Evict(dir string, limits Limits, dryRun bool) (Outcome, error)
}

// Commands runs the native prune commands.
type Commands interface {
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
	// Started is told of a native command before it runs, or in a dry run instead of running it.
	Started func(Result)
	// Finished is told of each result that Run also returns, except a native command's dry run.
	Finished func(Result)
}

// Options change one run.
type Options struct {
	DryRun bool
	MaxAge time.Duration // replaces every target's own, unless zero
	// Fix is for `evict doctor --fix`. It leaves out every cache that is not over its limit.
	Fix bool
}

// Result says what a run did to one target.
type Result struct {
	Target  Target
	Command []string // the native command that ran, or would run
	Outcome Outcome  // of evicting files; empty for a native target
	Err     error
}

// Run goes through targets in order and leaves out those with nothing to do: a missing directory, or a native target that
// is not over its limit. It measures a cache right before its turn, because the command of an earlier one may have trimmed
// it. A directory that cannot be measured gives an error, in a dry run too. One target's failure does not stop the next.
func (r Runner) Run(targets []Target, opts Options) []Result {
	results := []Result{}
	for _, t := range targets {
		due := true
		var err error
		if opts.Fix || t.IsNative() {
			due, err = r.isDue(t, opts)
		}
		if opts.Fix {
			r.Index.Forget(t.Dir) // the entry may hold an older size
		}
		if err != nil {
			results = append(results, r.finish(Result{Target: t, Err: err}))
			continue
		}
		if !due {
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

// isDue measures t to tell whether it is over its limit. A native target without a limit is always due, but not in a fix,
// which is for limits only. A missing cache is never due. A size that leaves out what cannot be read counts when more
// would change nothing: without a limit, or already over it.
func (r Runner) isDue(t Target, opts Options) (bool, error) {
	bytes, exists, err := r.Caches.Size(t.Dir)
	hasLimit := t.MaxBytes > 0
	if _, ok := errors.AsType[UnreadableError](err); ok && (!hasLimit || t.OverLimit(bytes)) {
		exists, err = true, nil
	}
	if err != nil || !exists {
		return false, err
	}
	return t.OverLimit(bytes) || !hasLimit && !opts.Fix, nil
}

func (r Runner) evictFiles(t Target, opts Options) (Result, bool) {
	limits := Limits{MaxAge: cmp.Or(opts.MaxAge, t.MaxAge), MinAge: t.MinAge, MaxBytes: t.MaxBytes}
	outcome, err := r.Caches.Evict(t.Dir, limits, opts.DryRun)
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
