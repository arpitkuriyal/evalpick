package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/arpitkuriyal/evalpick/internal/history"
	"github.com/arpitkuriyal/evalpick/internal/selector"
)

const selectUsage = "Usage: eval-diet select --max-tests N [--json] HISTORY.json"
const usage = selectUsage + "\n       " + backtestUsage

func main() {
	// Keep reports on stdout so users can redirect JSON to a file. Errors go
	// to stderr and a nonzero exit status lets scripts detect failure.
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "eval-diet: %s\n", err)
		os.Exit(1)
	}
}

// run handles the command, reads the history, and writes the requested report.
// Taking arguments and an output writer lets tests exercise the same path
// as the CLI without starting another process.
func run(args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "select":
		return runSelect(args[1:], out)
	case "backtest":
		return runBacktest(args[1:], out)
	default:
		return errors.New(usage)
	}
}

func runSelect(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("select", flag.ContinueOnError)
	// Handle flag errors and help here so the CLI controls where they appear.
	flags.SetOutput(io.Discard)
	// The negative default distinguishes an omitted budget from a valid budget of zero.
	maxTests := flags.Int("max-tests", -1, "maximum number of selected tests")
	jsonOutput := flags.Bool("json", false, "write the selection report as JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, selectUsage)
			return err
		}
		return err
	}
	if flags.NArg() != 1 || *maxTests < 0 {
		return errors.New(selectUsage)
	}

	// The single positional argument is the history file. Close it on every
	// return after a successful open, including when validation fails.
	file, err := os.Open(flags.Arg(0))
	if err != nil {
		return err
	}
	defer file.Close()

	// The history package interprets runner outcomes. The selector works from
	// those comparisons and can stay independent of the file format.
	input, err := history.Read(file)
	if err != nil {
		return err
	}
	report, err := selector.Select(input, *maxTests)
	if err != nil {
		return err
	}
	if *jsonOutput {
		return writeJSON(out, report)
	}
	return printReport(out, report)
}

func writeJSON(out io.Writer, report any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

// printReport formats the selector's report for a person reading the terminal.
// Build the text in memory and return any error from writing it to the caller.
func printReport(out io.Writer, report selector.Report) error {
	var text strings.Builder
	fmt.Fprintf(&text, "Selected %d tests (budget %d)\n", len(report.Selected), report.MaxTests)
	for _, pick := range report.Selected {
		fmt.Fprintf(&text, "  %s (%s)", pick.CaseID, pick.Reason)
		if len(pick.NewlyCaughtIDs) > 0 {
			fmt.Fprintf(&text, " catches %s", strings.Join(pick.NewlyCaughtIDs, ", "))
		}
		fmt.Fprintln(&text)
	}
	if report.RegressedChanges == 0 {
		fmt.Fprintln(&text, "No confirmed historical regressions available to measure coverage.")
	} else {
		fmt.Fprintf(&text, "Would have caught %d of %d confirmed regressing changes in this history.\n",
			report.CaughtChanges, report.RegressedChanges)
	}
	for _, change := range report.Missed {
		fmt.Fprintf(&text, "  Missed %s (regressed cases: %s)\n", change.ChangeID, strings.Join(change.CaseIDs, ", "))
	}
	for _, change := range report.Incomplete {
		fmt.Fprintf(&text, "  Unknown results for %s (cases: %s)\n", change.ChangeID, strings.Join(change.CaseIDs, ", "))
	}
	_, err := io.WriteString(out, text.String())
	return err
}
