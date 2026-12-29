package main

import (
	"context"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/config"
	"github.com/alexrios/evict/doctor"
	"github.com/alexrios/evict/index"
	"github.com/alexrios/evict/internal/eviction"
	"github.com/alexrios/evict/internal/tui"
	"github.com/alexrios/evict/paths"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "status":
		os.Exit(cmdStatus(os.Args[2:]))
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "doctor":
		os.Exit(cmdDoctor(os.Args[2:]))
	case "tui":
		os.Exit(cmdTUI(os.Args[2:]))
	case "init":
		os.Exit(cmdInit(os.Args[2:]))
	case "daemon":
		os.Exit(cmdDaemon(os.Args[2:]))
	case "version", "-v", "--version":
		fmt.Printf("evict %s\n", version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "evict: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println(`evict — cross-platform developer cache trimmer and policy checker

Usage:
  evict status [--json] [--fresh] [--cached] [--config path]  Show current size and cap of managed caches
  evict run [--json] [flags]                                  Evict stale files by age and LRU size cap
  evict doctor [--json] [--fresh] [--cached] [--fix] [--config path]  Audit policies and optionally apply fixes
  evict tui [--config path]                                   Launch the interactive Limoni terminal UI
  evict daemon [run|status|stop] [--config path]              Run or query the live Linux cache-index daemon
  evict init [--force]                                        Write a starter TOML config file
  evict version                                               Print version and exit

Flags for "run":
  --dry-run                              Report what would be removed without deleting
  --max-age duration                     Override max file age (e.g. 720h; 0 keeps target default)
  --json                                 Emit structured JSON to stdout
  --config path                          Path to TOML config file`)
}

func loadResolved(configPath string) (config.Resolved, []doctor.CheckSpec, error) {
	resolved, err := config.Load(configPath)
	if err != nil {
		return config.Resolved{}, nil, err
	}
	specs := make([]doctor.CheckSpec, 0, len(resolved.Checks))
	for _, c := range resolved.Checks {
		enabled := true
		if c.Enabled != nil {
			enabled = *c.Enabled
		}
		expectExit := 0
		if c.ExpectExit != nil {
			expectExit = *c.ExpectExit
		}
		specs = append(specs, doctor.CheckSpec{
			Name:       c.Name,
			Type:       c.Type,
			OS:         c.OS,
			Enabled:    enabled,
			Var:        c.Var,
			Cmd:        c.Cmd,
			ExpectExit: expectExit,
			Message:    c.Message,
			Suggestion: c.Suggestion,
		})
	}
	return resolved, specs, nil
}

type statusItemJSON struct {
	Name       string `json:"name"`
	Category   string `json:"category,omitempty"`
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	LimitBytes int64  `json:"limitBytes"`
	Size       string `json:"size"`
	Limit      string `json:"limit"`
	OverLimit  bool   `json:"overLimit"`
}

type statusReportJSON struct {
	Targets    []statusItemJSON `json:"targets"`
	TotalBytes int64            `json:"totalBytes"`
	Total      string           `json:"total"`
}

// scanOrLookup returns the size of each target; allocated makes that the allocated disk space.
func scanOrLookup(targets []paths.Target, fresh, cached, allocated bool) ([]cache.ScanResult, []error) {
	sockPath := index.DefaultSocketPath()
	idxPath := index.DefaultIndexPath()
	if !fresh {
		if scans, errs, ok := index.Lookup(sockPath, targets); ok && (!allocated || knowAllocated(scans)) {
			return chooseSize(scans, allocated), errs
		}
		if cached {
			if scans, errs, ok := index.LookupFile(idxPath, targets); ok && (!allocated || knowAllocated(scans)) {
				return chooseSize(scans, allocated), errs
			}
		}
	}
	dirs := make([]string, len(targets))
	for i, t := range targets {
		dirs[i] = t.Dir
	}
	scans, errs := cache.ScanTotalsMany(dirs)
	s, err := index.Load(idxPath)
	if err != nil {
		// Self-heal corrupt index.json instead of leaving it broken forever.
		s = index.NewStore()
	}
	s = s.UpdateFromScans(targets, scans, errs, "scan", time.Now().UTC())
	_ = index.Save(idxPath, s)
	return chooseSize(scans, allocated), errs
}

// knowAllocated is false for sizes from the index or daemon of an evict that did not count allocated disk space.
func knowAllocated(scans []cache.ScanResult) bool {
	return !slices.ContainsFunc(scans, func(r cache.ScanResult) bool { return r.TotalBytes > 0 && r.AllocatedBytes == 0 })
}

func chooseSize(scans []cache.ScanResult, allocated bool) []cache.ScanResult {
	if allocated {
		for i := range scans {
			scans[i] = scans[i].Allocated()
		}
	}
	return scans
}

func cmdStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit structured JSON to stdout")
	fresh := fs.Bool("fresh", false, "bypass daemon/index and force a live scan")
	cached := fs.Bool("cached", false, "allow static index.json snapshot when daemon is not running")
	cfgPath := fs.String("config", "", "path to TOML config file")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	resolved, _, err := loadResolved(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "evict: %v\n", err)
		return 1
	}

	report := statusReportJSON{Targets: []statusItemJSON{}}
	scans, errs := scanOrLookup(resolved.Targets, *fresh, *cached, resolved.Allocated)
	for i, t := range resolved.Targets {
		scan, err := scans[i], errs[i]
		if err != nil {
			fmt.Fprintf(os.Stderr, "warn: %s: %v\n", t.Name, err)
			continue
		}
		if !scan.Exists {
			continue
		}
		report.TotalBytes += scan.TotalBytes
		report.Targets = append(report.Targets, statusItemJSON{
			Name:       t.Name,
			Category:   t.Category,
			Path:       t.Dir,
			Bytes:      scan.TotalBytes,
			LimitBytes: t.MaxBytes,
			Size:       doctor.FormatBytes(scan.TotalBytes),
			Limit:      doctor.FormatBytes(t.MaxBytes),
			OverLimit:  t.MaxBytes > 0 && scan.TotalBytes > t.MaxBytes,
		})
	}
	report.Total = doctor.FormatBytes(report.TotalBytes)

	if *asJSON {
		return writeJSON(report)
	}

	c := newColorizer(os.Stdout)
	fmt.Println(c.dim(fmt.Sprintf("%-10s %10s %10s  %s", "TARGET", "SIZE", "LIMIT", "PATH")))
	for _, item := range report.Targets {
		line := fmt.Sprintf("%-10s %10s %10s  %s", item.Name, item.Size, item.Limit, item.Path)
		if item.OverLimit {
			fmt.Println(c.yellow(line))
		} else {
			fmt.Println(line)
		}
	}
	fmt.Println(c.boldCyan(fmt.Sprintf("%-10s %10s", "TOTAL", report.Total)))
	return 0
}

type runItemJSON struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	Mode           string `json:"mode"`
	BeforeBytes    int64  `json:"beforeBytes"`
	AfterBytes     int64  `json:"afterBytes"`
	ReclaimedBytes int64  `json:"reclaimedBytes"`
	RemovedFiles   int    `json:"removedFiles"`
	Command        string `json:"command,omitempty"`
	Error          string `json:"error,omitempty"`
}

type runReportJSON struct {
	DryRun              bool          `json:"dryRun"`
	Results             []runItemJSON `json:"results"`
	TotalReclaimedBytes int64         `json:"totalReclaimedBytes"`
	TotalReclaimed      string        `json:"totalReclaimed"`
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "report what would be removed without deleting")
	maxAgeOverride := fs.Duration("max-age", 0, "override max file age for all targets")
	asJSON := fs.Bool("json", false, "emit structured JSON to stdout")
	cfgPath := fs.String("config", "", "path to TOML config file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *maxAgeOverride < 0 {
		fmt.Fprintf(os.Stderr, "evict: negative --max-age not allowed: %v\n", *maxAgeOverride)
		return 2
	}

	resolved, _, err := loadResolved(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "evict: %v\n", err)
		return 1
	}

	results := eviction.Runner{
		Caches:    diskCaches{allocated: resolved.Allocated},
		Commands:  processes{stdout: commandOutput(*asJSON), stderr: os.Stderr},
		Index:     sizeIndex{allocated: resolved.Allocated},
		Protected: protectedDirs(),
		Started: func(r eviction.Result) {
			if !*asJSON {
				printStarted(r, *dryRun)
			}
		},
		Finished: func(r eviction.Result) {
			if !*asJSON {
				printFinished(r, *dryRun)
			}
		},
	}.Run(resolved.Targets, eviction.Options{DryRun: *dryRun, MaxAge: *maxAgeOverride})

	report := runReportJSON{
		DryRun:  *dryRun,
		Results: []runItemJSON{},
	}
	var exitCode int
	for _, r := range results {
		if r.Err != nil {
			exitCode = 1
		}
		report.TotalReclaimedBytes += r.Outcome.ReclaimedBytes
		report.Results = append(report.Results, newRunItemJSON(r))
	}
	report.TotalReclaimed = doctor.FormatBytes(report.TotalReclaimedBytes)

	if *asJSON {
		if code := writeJSON(report); code != 0 {
			return code
		}
		return exitCode
	}

	verb := "Reclaimed"
	if *dryRun {
		verb = "Would reclaim"
	}
	fmt.Printf("\n%s %s across file-evicted caches.\n", verb, report.TotalReclaimed)
	return exitCode
}

// commandOutput keeps what a native command prints out of the JSON on stdout.
func commandOutput(asJSON bool) *os.File {
	if asJSON {
		return os.Stderr
	}
	return os.Stdout
}

func newRunItemJSON(r eviction.Result) runItemJSON {
	item := runItemJSON{
		Name:           r.Target.Name,
		Path:           r.Target.Dir,
		Mode:           "evict",
		BeforeBytes:    r.Outcome.BeforeBytes,
		AfterBytes:     r.Outcome.AfterBytes,
		ReclaimedBytes: r.Outcome.ReclaimedBytes,
		RemovedFiles:   r.Outcome.RemovedFiles,
		Command:        strings.Join(r.Command, " "),
	}
	if r.Target.IsDirOnly {
		item.Mode = "native"
	}
	if r.Err != nil {
		item.Error = r.Err.Error()
	}
	return item
}

func printStarted(r eviction.Result, dryRun bool) {
	command := strings.Join(r.Command, " ")
	if dryRun {
		fmt.Printf("[DRY]  %-10s would run: %s\n", r.Target.Name, command)
		return
	}
	fmt.Printf("[RUN]  %-10s %s\n", r.Target.Name, command)
}

func printFinished(r eviction.Result, dryRun bool) {
	if r.Err != nil {
		fmt.Fprintf(os.Stderr, "[WARN] %-10s %v\n", r.Target.Name, r.Err)
		return
	}
	if r.Target.IsDirOnly {
		return
	}
	verb := "reclaimed"
	if dryRun {
		verb = "would reclaim"
	}
	fmt.Printf("[OK]   %-10s %s %s (%d files, %s -> %s)\n",
		r.Target.Name,
		verb,
		doctor.FormatBytes(r.Outcome.ReclaimedBytes),
		r.Outcome.RemovedFiles,
		doctor.FormatBytes(r.Outcome.BeforeBytes),
		doctor.FormatBytes(r.Outcome.AfterBytes),
	)
}

type doctorFindingJSON struct {
	Name       string        `json:"name"`
	Status     doctor.Status `json:"status"`
	Message    string        `json:"message"`
	Suggestion string        `json:"suggestion,omitempty"`
}

type doctorReportJSON struct {
	Findings []doctorFindingJSON `json:"findings"`
	Warnings int                 `json:"warnings"`
}

type doctorFixResultJSON struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

type doctorFixReportJSON struct {
	Fixes    []doctorFixResultJSON `json:"fixes"`
	Failed   int                   `json:"failed"`
	Executed int                   `json:"executed"`
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit structured JSON to stdout")
	fresh := fs.Bool("fresh", false, "bypass daemon/index and force a live scan")
	cached := fs.Bool("cached", false, "allow static index.json snapshot when daemon is not running")
	fix := fs.Bool("fix", false, "run suggested fix commands for warnings")
	cfgPath := fs.String("config", "", "path to TOML config file")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	resolved, checks, err := loadResolved(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "evict: %v\n", err)
		return 1
	}

	findings := doctor.RunChecks(checks)
	scans, errs := scanOrLookup(resolved.Targets, *fresh || *fix, *cached && !*fix, resolved.Allocated)
	for i, t := range resolved.Targets {
		if f, ok := doctor.CheckTarget(t, scans[i], errs[i]); ok {
			findings = append(findings, f)
		}
	}
	if *fix {
		return runDoctorFixes(findings, resolved.Targets, pathCheck(), *cfgPath, *asJSON)
	}

	report := doctorReportJSON{Findings: make([]doctorFindingJSON, 0, len(findings))}
	for _, f := range findings {
		report.Findings = append(report.Findings, doctorFindingJSON{
			Name:       f.Name,
			Status:     f.Status,
			Message:    f.Message,
			Suggestion: f.Suggestion,
		})
		if f.Status == doctor.StatusWarn {
			report.Warnings++
		}
	}

	if *asJSON {
		if code := writeJSON(report); code != 0 {
			return code
		}
		if report.Warnings > 0 {
			return 1
		}
		return 0
	}

	c := newColorizer(os.Stdout)
	for _, f := range report.Findings {
		badge := fmt.Sprintf("[%-4s]", f.Status)
		switch f.Status {
		case doctor.StatusOK:
			badge = c.green(badge)
		case doctor.StatusWarn:
			badge = c.yellow(badge)
		case doctor.StatusSkip:
			badge = c.dim(badge)
		}
		fmt.Printf("%s %-14s %s\n", badge, f.Name, f.Message)
		if f.Suggestion != "" {
			fmt.Println(c.dim(fmt.Sprintf("       -> %s", f.Suggestion)))
		}
	}
	if report.Warnings > 0 {
		fmt.Printf("\n%s\n", c.yellow(fmt.Sprintf("%d warning(s) found.", report.Warnings)))
		return 1
	}
	fmt.Printf("\n%s\n", c.green("All checks passed."))
	return 0
}

// runDoctorFixes starts the fix of each warning. A native target that check returns an error for gets that error as a
// failed fix instead, also without a warning. The check comes right before the command, because an earlier fix may have
// changed the path. The other targets' fix is `evict run`, which checks them itself.
func runDoctorFixes(findings []doctor.Finding, targets []paths.Target, check func(paths.Target) error, cfgPath string, asJSON bool) int {
	c := newColorizer(os.Stdout)
	report := doctorFixReportJSON{Fixes: []doctorFixResultJSON{}}
	seenCmds := make(map[string]bool)
	targetDirs := make(map[string]string, len(targets))
	unchecked := make(map[string]paths.Target)
	for _, t := range targets {
		name := "cache:" + t.Name
		targetDirs[name] = t.Dir
		if t.IsNative() {
			unchecked[name] = t
		}
	}
	passes := func(name string) bool {
		t, ok := unchecked[name]
		if !ok {
			return true
		}
		delete(unchecked, name)
		err := check(t)
		if err == nil {
			return true
		}
		report.Failed++
		report.Fixes = append(report.Fixes, doctorFixResultJSON{Name: name, Error: err.Error()})
		if !asJSON {
			fmt.Printf("%s %-14s %v\n", c.red("[FAIL]"), name, err)
		}
		return false
	}

	for _, f := range findings {
		if f.Status != doctor.StatusWarn || len(f.FixCmd) == 0 || !passes(f.Name) {
			continue
		}
		args := f.FixCmd[1:]
		bin := f.FixCmd[0]
		if bin == "evict" && cfgPath != "" {
			args = append(append([]string(nil), args...), "--config", cfgPath)
		}
		cmdKey := strings.Join(append([]string{bin}, args...), "\x00")
		if seenCmds[cmdKey] {
			continue
		}
		seenCmds[cmdKey] = true

		cmdLine := strings.Join(append([]string{bin}, args...), " ")
		report.Executed++

		res := doctorFixResultJSON{
			Name:    f.Name,
			Command: cmdLine,
			OK:      true,
		}

		isSelf := bin == "evict"
		if isSelf {
			if exe, err := os.Executable(); err == nil {
				bin = exe
			}
		}

		cmd := exec.Command(bin, args...)
		if asJSON {
			cmd.Stdout = os.Stderr
			cmd.Stderr = os.Stderr
		} else {
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
		}

		if err := cmd.Run(); err != nil {
			res.OK = false
			res.Error = err.Error()
			report.Failed++
			if !asJSON {
				fmt.Printf("%s %-14s %s: %v\n", c.red("[FAIL]"), f.Name, cmdLine, err)
			}
		} else if !asJSON {
			fmt.Printf("%s %-14s %s\n", c.green("[OK  ]"), f.Name, cmdLine)
		}
		if !isSelf {
			if dir, ok := targetDirs[f.Name]; ok {
				_ = index.DeleteTarget(index.DefaultIndexPath(), dir)
			}
		}
		report.Fixes = append(report.Fixes, res)
	}
	for _, t := range targets {
		passes("cache:" + t.Name) // the targets without a fixable warning
	}

	if asJSON {
		if code := writeJSON(report); code != 0 {
			return code
		}
		if report.Failed > 0 {
			return 1
		}
		return 0
	}

	if len(report.Fixes) == 0 {
		fmt.Println("No fixable warnings found.")
		return 0
	}
	if report.Failed > 0 {
		fmt.Printf("\n%s\n", c.red(fmt.Sprintf("%d of %d fix(es) failed.", report.Failed, len(report.Fixes))))
		return 1
	}
	fmt.Printf("\n%s\n", c.green(fmt.Sprintf("%d fix(es) applied successfully.", report.Executed)))
	return 0
}

func cmdTUI(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to TOML config file")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	resolved, checks, err := loadResolved(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "evict: %v\n", err)
		return 1
	}
	if err := tui.Run(context.Background(), resolved.Targets, checks, resolved.Allocated, pathCheck(), screenPrune(resolved.Allocated)); err != nil {
		fmt.Fprintf(os.Stderr, "evict tui: %v\n", err)
		return 1
	}
	return 0
}

func cmdDaemon(args []string) int {
	sub := "run"
	explicitSub := false
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		explicitSub = true
		rest = args[1:]
	}

	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to TOML config file")
	if err := fs.Parse(rest); err != nil {
		return 2
	}
	if !explicitSub && fs.NArg() == 1 {
		sub = fs.Arg(0)
	} else if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "evict daemon: unexpected argument(s): %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	sockPath := index.DefaultSocketPath()
	idxPath := index.DefaultIndexPath()

	switch sub {
	case "status":
		st, err := index.QueryDaemonStats(sockPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "evict daemon: not running (%v)\n", err)
			return 1
		}
		fmt.Printf("running pid=%d watchedDirs=%d targets=%d rescans=%d degraded=%v lastUpdated=%s\nsocket: %s\nindex:  %s\n",
			st.PID, st.WatchedDirs, st.Targets, st.Rescans, st.Degraded, st.LastUpdated.Format(time.RFC3339), st.SocketPath, st.IndexPath)
		if st.Degraded {
			fmt.Fprintf(os.Stderr, "warning: daemon degraded: %s\n", st.LastError)
			return 1
		}
		return 0
	case "stop":
		if err := index.StopDaemon(sockPath); err != nil {
			fmt.Fprintf(os.Stderr, "evict daemon: stop failed: %v\n", err)
			return 1
		}
		fmt.Println("Stopped evict daemon.")
		return 0
	case "run":
		resolved, _, err := loadResolved(*cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "evict: %v\n", err)
			return 1
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := index.RunDaemon(ctx, resolved.Targets, sockPath, idxPath); err != nil {
			fmt.Fprintf(os.Stderr, "evict daemon: %v\n", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "evict daemon: unknown subcommand %q (expected run, status, or stop)\n", sub)
		return 2
	}
}

func cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	force := fs.Bool("force", false, "overwrite existing config file")
	cfgPath := fs.String("config", "", "path to TOML config file")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	target := *cfgPath
	if target == "" {
		target = config.DefaultPath()
	}
	if target == "" {
		fmt.Fprintln(os.Stderr, "evict: could not determine default config path")
		return 1
	}
	if !*force {
		if _, err := os.Stat(target); err == nil {
			fmt.Fprintf(os.Stderr, "evict: %s already exists (use --force to overwrite)\n", target)
			return 1
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "evict: %v\n", err)
		return 1
	}
	if err := os.WriteFile(target, []byte(config.DefaultTOML()), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "evict: %v\n", err)
		return 1
	}
	fmt.Printf("Wrote starter config to %s\n", target)
	return 0
}

func writeJSON(v any) int {
	data, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "evict: marshal json: %v\n", err)
		return 1
	}
	_, err = os.Stdout.Write(append(data, '\n'))
	if err != nil {
		fmt.Fprintf(os.Stderr, "evict: write json: %v\n", err)
		return 1
	}
	return 0
}

type colorizer struct {
	enabled bool
}

func newColorizer(f *os.File) colorizer {
	if _, noColor := os.LookupEnv("NO_COLOR"); noColor {
		return colorizer{}
	}
	if os.Getenv("TERM") == "dumb" {
		return colorizer{}
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return colorizer{}
	}
	return colorizer{enabled: true}
}

func (c colorizer) wrap(code, s string) string {
	if !c.enabled {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (c colorizer) dim(s string) string      { return c.wrap("90", s) }
func (c colorizer) red(s string) string      { return c.wrap("31", s) }
func (c colorizer) green(s string) string    { return c.wrap("32", s) }
func (c colorizer) yellow(s string) string   { return c.wrap("33", s) }
func (c colorizer) boldCyan(s string) string { return c.wrap("1;36", s) }
