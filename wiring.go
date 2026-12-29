package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/index"
	"github.com/alexrios/evict/internal/eviction"
	"github.com/alexrios/evict/paths"
)

// diskCaches is eviction.Caches on this machine's file system.
type diskCaches struct {
	allocated bool // count allocated disk space
}

func (diskCaches) Resolve(dir string) (string, bool, error) {
	real, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	return real, err == nil, err
}

func (diskCaches) Check(dir string) (bool, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("%w: %s", eviction.ErrNotDirectory, dir)
	}
	return err == nil, err
}

func (diskCaches) CheckLink(dir string) error {
	dir = filepath.Clean(dir) // with a slash at the end, Lstat would follow the link
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("broken link: %s", dir)
	}
	return nil
}

func (diskCaches) Same(a, b string) (bool, error) {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	for _, err := range []error{errA, errB} {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return errA == nil && errB == nil && os.SameFile(infoA, infoB), nil
}

func (c diskCaches) Size(dir string) (int64, bool, error) {
	scan, err := cache.ScanTotals(dir)
	if c.allocated {
		scan = scan.Allocated()
	}
	return scan.TotalBytes, scan.Exists, err
}

func (c diskCaches) Evict(dir string, limits eviction.Limits, dryRun bool) (eviction.Outcome, error) {
	return cache.Prune(cache.PruneInput{
		Dir: dir, MaxAge: limits.MaxAge, MinAge: limits.MinAge, MaxBytes: limits.MaxBytes,
		Allocated: c.allocated, DryRun: dryRun,
	})
}

// processes is eviction.Commands, with the commands' output sent to stdout and stderr.
type processes struct {
	stdout, stderr io.Writer
}

func (processes) Installed(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (p processes) Run(command []string, env map[string]string) error {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = os.Environ()
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value) // the last one of a name wins
	}
	cmd.Stdout = p.stdout
	cmd.Stderr = p.stderr
	return cmd.Run()
}

// sizeIndex is eviction.Index in the index file. A failed write only costs the next status a scan.
type sizeIndex struct {
	allocated bool // the runner counts allocated disk space
}

// Record forgets the entry when bytes are allocated ones, because an entry needs both sizes.
func (i sizeIndex) Record(dir string, bytes int64) {
	if i.allocated {
		i.Forget(dir)
		return
	}
	scan := cache.ScanResult{Dir: dir, Exists: true, TotalBytes: bytes}
	_ = index.UpdateTarget(index.DefaultIndexPath(), dir, scan, time.Now().UTC())
}

func (sizeIndex) Forget(dir string) {
	_ = index.DeleteTarget(index.DefaultIndexPath(), dir)
}

// protectedDirs returns the home directories: $HOME, the account's own, which a service may run without, and where each
// of them leads through links. It leaves out one that is unknown, but not a relative $HOME, which the runner refuses.
func protectedDirs() []string {
	var homes []string
	if home := os.Getenv("HOME"); home != "" {
		homes = append(homes, home)
	}
	if account, err := user.Current(); err == nil && filepath.IsAbs(account.HomeDir) {
		homes = append(homes, account.HomeDir)
	}
	var dirs []string
	add := func(dir string) {
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	for _, home := range homes {
		add(home)
		if resolved, err := filepath.EvalSymlinks(home); err == nil {
			add(resolved)
		}
	}
	return dirs
}

// pathCheck returns the check of a target's path that `evict run` makes.
func pathCheck() func(t paths.Target) error {
	return eviction.Runner{Caches: diskCaches{}, Protected: protectedDirs()}.Check
}

// screenPrune is pruneOne as the interactive screen calls it.
func screenPrune(allocated bool) func(t paths.Target, dryRun bool) (eviction.Result, bool) {
	return func(t paths.Target, dryRun bool) (eviction.Result, bool) { return pruneOne(t, dryRun, allocated) }
}

// pruneOne holds one target to its limits as `evict run` does, printing nothing. False means that there was nothing to
// do. A failed command's own message replaces its exit status as the error.
func pruneOne(t paths.Target, dryRun, allocated bool) (eviction.Result, bool) {
	var printed bytes.Buffer
	ignore := func(eviction.Result) {}
	results := eviction.Runner{
		Caches:    diskCaches{allocated: allocated},
		Commands:  processes{stdout: &printed, stderr: &printed},
		Index:     sizeIndex{allocated: allocated},
		Protected: protectedDirs(),
		Started:   ignore,
		Finished:  ignore,
	}.Run([]paths.Target{t}, eviction.Options{DryRun: dryRun})
	if len(results) == 0 {
		return eviction.Result{}, false
	}
	result := results[0]
	if message := strings.TrimSpace(printed.String()); result.Err != nil && message != "" {
		result.Err = errors.New(message)
	}
	return result, true
}
