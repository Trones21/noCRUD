// Command nocrud runs backend user flow simulations — the Go counterpart of
// python/noCRUD.py.
//
// Architecture of any test runner (this file is the whole of steps 1 and 3):
//
//  1. Get the set of tests to be run
//  2. Run tests and collect results
//  3. Print results
//
// Steps 2 and 3 aren't completely mutually exclusive — serial mode prints a few
// specific things while running and then just prints a summary at the end.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Trones21/noCRUD/go/config"
	"github.com/Trones21/noCRUD/go/nocrud"
	"github.com/Trones21/noCRUD/go/runners"
	"github.com/Trones21/noCRUD/go/utils/dbclient"
	"github.com/Trones21/noCRUD/go/utils/perf"
	"github.com/Trones21/noCRUD/go/utils/printing"
	"github.com/Trones21/noCRUD/go/utils/results"

	// Registers the flows. Every file in this package that calls
	// nocrud.Register in its init() shows up here — the Go equivalent of the
	// Python runner's folder collector.
	_ "github.com/Trones21/noCRUD/go/flows"
)

type options struct {
	serial   bool
	perf     bool
	jobs     int
	flows    stringList
	exclude  stringList
	verbose  int
	crud     bool
	request  bool
	all      bool
	list     bool
	metric   string
	threshld float64
	jsonPath string
}

func main() {
	os.Exit(run())
}

func run() int {
	opts := parseFlags()

	selected, err := selectFlows(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}

	// ---------------------------------------------------------------
	// Options that don't run any flows
	// ---------------------------------------------------------------
	if opts.list {
		if !opts.anythingSelected() {
			listFlows(os.Stdout)
			return 0
		}
		if len(selected) == 0 {
			fmt.Println("No flows match that selection.")
			return 1
		}
		fmt.Print(listing(selected, true))
		return 0
	}
	if len(selected) == 0 {
		fmt.Fprintf(os.Stderr, "No flows match that selection. Registered flows:\n%s", flowListing())
		return 2
	}

	if opts.verbose > 0 {
		// The API client reads this, the same variable the Python runner's
		// workers inherit, so it also works without the flag.
		os.Setenv("NOCRUD_VERBOSE", fmt.Sprint(opts.verbose))
	}

	// ---------------------------------------------------------------
	// "Main"
	// ---------------------------------------------------------------
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var run *perf.Run
	if opts.perf {
		run, err = perf.InitRun(config.RunnerDir())
		if err != nil {
			fmt.Fprintln(os.Stderr, "perf:", err)
			return 2
		}
		fmt.Printf("⏱  Perf collection on — run id %s\n", run.ID)
	}

	start := time.Now()
	startedAt := start.UTC().Format(time.RFC3339)

	parallel := !opts.serial
	if opts.serial {
		// Serial only. Provisioning takes care of this per flow in parallel
		// mode, where each flow has its own database to begin with.
		printing.GroupSeparator(os.Stdout, "Initial Setup")
		if err := resetSerialDatabase(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}

	printing.GroupSeparator(os.Stdout, "Run Flows")
	fmt.Printf("Flows to run: %v\n", names(selected))

	results := runners.Run(ctx, selected, runners.Options{
		Parallel: parallel,
		Jobs:     opts.jobs,
		Run:      run,
		Out:      os.Stdout,
	})

	passed := runners.PrintSummary(os.Stdout, results)

	printing.Rule(os.Stdout, 80)
	elapsed := time.Since(start)
	fmt.Printf("\nTest runner took: %.6f seconds\n", elapsed.Seconds())

	// A failure to write results must not change the run's verdict — the flows
	// already told us what we came to find out.
	if opts.jsonPath != "" {
		if err := writeResults(opts, results, passed, startedAt, elapsed); err != nil {
			fmt.Fprintln(os.Stderr, err)
		} else {
			fmt.Printf("Results written to %s\n", opts.jsonPath)
		}
	}

	if run != nil {
		printing.GroupSeparator(os.Stdout, "Timings")
		if _, err := perf.CompareAndPrint(os.Stdout, config.RunnerDir(), run.Dir, opts.threshld, opts.metric); err != nil {
			fmt.Fprintln(os.Stderr, "perf:", err)
		}
		fmt.Println("\nSet this run as the baseline to compare against next time:\n" +
			"  go run ./cmd/perfreport --set-baseline")
	}

	if !passed {
		return 1
	}
	return 0
}

// writeResults records what the run did, for anything that isn't a human
// reading the terminal.
//
// Note this file keeps flow names: it is local, and the names are most of what
// makes it useful. The share skill builds its own payload from an allowlist
// rather than uploading this.
func writeResults(opts options, rs []runners.Result, passed bool, startedAt string, elapsed time.Duration) error {
	file := results.File{
		Runner:    "go",
		RunnerSHA: runnerSHA(),
		StartedAt: startedAt,
		WallMS:    float64(elapsed.Nanoseconds()) / 1e6,
		Mode:      "parallel",
		Jobs:      opts.jobs,
		Passed:    passed,
	}
	if opts.serial {
		file.Mode = "serial"
		file.Jobs = 0
	} else if file.Jobs == 0 {
		// Record the concurrency actually used, not the unset flag — the
		// runner defaults to GOMAXPROCS, and "how parallel was this" is the
		// interesting number.
		file.Jobs = runtime.GOMAXPROCS(0)
	}

	for _, r := range rs {
		flow := results.Flow{
			Name:         r.Flow.Name,
			Kind:         string(r.Flow.Kind),
			OK:           !r.Failed(),
			MS:           float64(r.Duration.Nanoseconds()) / 1e6,
			Summary:      results.StripANSI(r.Formatted),
			LastExchange: r.LastExchange,
		}
		if r.Err != nil {
			flow.Error = r.Err.Error()
		}
		file.Flows = append(file.Flows, flow)
	}

	return results.Write(opts.jsonPath, file)
}

// runnerSHA is noCRUD's own commit, for telling which version of the runner
// produced a result. Not the app-under-test's.
func runnerSHA() string {
	cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	cmd.Dir = config.RunnerDir()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (o options) anythingSelected() bool {
	return len(o.flows) > 0 || len(o.exclude) > 0 || o.crud || o.request || o.all
}

// selectFlows narrows the registered flows to the ones a run (or a listing)
// covers: the scope flags pick the pool (-crud and -req together mean both;
// none of them, or -coll, means every flow), then -f keeps the names matching
// any of its patterns and -x drops the names matching any of its.
func selectFlows(opts options) ([]nocrud.Flow, error) {
	if !opts.anythingSelected() && !opts.list {
		return nil, fmt.Errorf("nothing selected: give -f PATTERN, -x PATTERN, -crud, -req or -coll (add -l to preview what a selection picks)\n\nRegistered flows:\n%s", flowListing())
	}

	pool := nocrud.All()
	if !opts.all && (opts.crud || opts.request) {
		pool = nil
		if opts.crud {
			pool = append(pool, nocrud.ByKind(nocrud.CRUD)...)
		}
		if opts.request {
			pool = append(pool, nocrud.ByKind(nocrud.Request)...)
		}
	}
	return nocrud.Match(pool, opts.flows, opts.exclude)
}

func requireNonEmpty(flows []nocrud.Flow, kind string) ([]nocrud.Flow, error) {
	if len(flows) == 0 {
		return nil, fmt.Errorf("no %s flows are registered — add one to the flows package (see go/flows/Readme.md)", kind)
	}
	return flows, nil
}

// resetSerialDatabase drops, migrates and reloads the database the app you
// started is already using.
func resetSerialDatabase(ctx context.Context) error {
	env := nocrud.EnvFromProcess()
	db, err := dbclient.New(ctx, env.DBConfig, os.Stdout)
	if err != nil {
		return fmt.Errorf("serial setup: %w", err)
	}
	defer db.Close(ctx)
	return db.Reset(ctx, env.Environ())
}

func listFlows(w io.Writer) {
	fmt.Fprint(w, flowListing())
}

func flowListing() string {
	return listing(nocrud.All(), false)
}

// listing groups flows by kind. hideEmpty drops a kind with nothing selected,
// which is noise when you're previewing a filter.
func listing(flows []nocrud.Flow, hideEmpty bool) string {
	byKind := map[nocrud.Kind][]nocrud.Flow{}
	for _, f := range flows {
		byKind[f.Kind] = append(byKind[f.Kind], f)
	}
	var b strings.Builder
	writeGroup := func(title string, flows []nocrud.Flow) {
		if hideEmpty && len(flows) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s:\n", title)
		if len(flows) == 0 {
			fmt.Fprintln(&b, "  (none)")
			return
		}
		for _, f := range flows {
			if f.Doc != "" {
				fmt.Fprintf(&b, "  %s — %s\n", f.Name, f.Doc)
			} else {
				fmt.Fprintf(&b, "  %s\n", f.Name)
			}
		}
	}
	writeGroup("CRUD FLOWS", byKind[nocrud.CRUD])
	writeGroup("REQUEST FLOWS", byKind[nocrud.Request])
	return b.String()
}

func names(flows []nocrud.Flow) []string {
	out := make([]string, len(flows))
	for i, f := range flows {
		out[i] = f.Name
	}
	return out
}

// ============================================================================
//  Flags
// ============================================================================

func parseFlags() options {
	var opts options

	// Go's flag package has no concept of long vs short names, so each flag is
	// registered under both spellings the Python CLI accepts.
	boolVar := func(p *bool, usage string, names ...string) {
		for _, n := range names {
			flag.BoolVar(p, n, false, usage)
		}
	}

	boolVar(&opts.serial, "Run flows serially, against an app you started yourself", "s", "serial")
	boolVar(&opts.perf, "Persist request timings for this run and compare against the baseline", "perf")
	boolVar(&opts.crud, "Limit the selection to crud flows", "crud")
	boolVar(&opts.request, "Limit the selection to request flows", "req", "request_flows")
	boolVar(&opts.all, "Select every registered flow", "coll", "collected")
	boolVar(&opts.list, "List the selected flows instead of running them (all flows if nothing is selected)", "l", "list")
	const fUsage = "Select flows whose name matches the regex `PATTERN`, anywhere in the name as with go test -run (^name$ for an exact name). Repeat the flag or comma-separate"
	flag.Var(&opts.flows, "f", fUsage)
	flag.Var(&opts.flows, "flows", fUsage)
	const xUsage = "Drop flows whose name matches the regex `PATTERN`. Repeat the flag or comma-separate"
	flag.Var(&opts.exclude, "x", xUsage)
	flag.Var(&opts.exclude, "exclude", xUsage)
	flag.Var((*verbosity)(&opts.verbose), "v", "Print every request (method, URL, headers, body); repeat (-v -v) or use -vv to add every response")
	flag.Var((*verbosity)(&opts.verbose), "verbose", "Same as -v")
	flag.BoolFunc("vv", "Print every request and every response", func(string) error {
		opts.verbose = 2
		return nil
	})
	flag.IntVar(&opts.jobs, "j", 0, "Max flows running at once in parallel mode (default: GOMAXPROCS)")
	flag.IntVar(&opts.jobs, "jobs", 0, "Max flows running at once in parallel mode (default: GOMAXPROCS)")
	flag.Float64Var(&opts.threshld, "threshold", 20, "Perf regression threshold, in percent")
	flag.StringVar(&opts.metric, "metric", "mean", "Perf metric to compare: mean, p95 or p99")
	flag.StringVar(&opts.jsonPath, "json", "", "Also write machine-readable results to this path")

	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Run backend user flow simulations.\n\nUsage:\n  %s [flags]\n\nFlags:\n", os.Args[0])
		flag.PrintDefaults()
		fmt.Fprint(flag.CommandLine.Output(), flowListing())
	}
	flag.Parse()

	return opts
}

// stringList collects a repeated (or comma-separated) flag value, standing in
// for argparse's nargs="+".
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*s = append(*s, part)
		}
	}
	return nil
}

// verbosity counts how many times -v was given, standing in for argparse's
// action="count". IsBoolFlag lets it be passed without a value.
type verbosity int

func (v *verbosity) String() string { return fmt.Sprint(int(*v)) }

func (v *verbosity) Set(string) error {
	*v++
	return nil
}

func (v *verbosity) IsBoolFlag() bool { return true }
