package main

import (
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/index"
	"github.com/alexrios/evict/internal/eviction"
)

// diskCaches is eviction.Caches on this machine's file system.
type diskCaches struct{}

func (diskCaches) Exists(dir string) bool {
	_, err := os.Stat(dir)
	return err == nil
}

func (diskCaches) Size(dir string) (int64, bool, error) {
	scan, err := cache.ScanTotals(dir)
	return scan.TotalBytes, scan.Exists, err
}

func (diskCaches) Evict(dir string, limits eviction.Limits, dryRun bool) (eviction.Outcome, error) {
	return cache.Prune(cache.PruneInput{Dir: dir, MaxAge: limits.MaxAge, MaxBytes: limits.MaxBytes, DryRun: dryRun})
}

// processes is eviction.Commands, with the commands' standard output sent to stdout.
type processes struct {
	stdout io.Writer
}

func (processes) Installed(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (p processes) Run(command []string) error {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdout = p.stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// sizeIndex is eviction.Index in the index file. A failed write only costs the next status a scan.
type sizeIndex struct{}

func (sizeIndex) Record(dir string, bytes int64) {
	scan := cache.ScanResult{Dir: dir, Exists: true, TotalBytes: bytes}
	_ = index.UpdateTarget(index.DefaultIndexPath(), dir, scan, time.Now().UTC())
}

func (sizeIndex) Forget(dir string) {
	_ = index.DeleteTarget(index.DefaultIndexPath(), dir)
}
