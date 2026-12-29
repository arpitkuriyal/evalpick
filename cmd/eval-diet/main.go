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

const usage = "Usage: eval-diet select --max-tests N [--json] HISTORY.json"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "eval-diet: %s\n", err)
		os.Exit(1)
	}
}

// run accepts arguments and an output writer so tests can exercise the CLI without a subprocess.
func run(args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) == 0 || args[0] != "select" {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("select", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	maxTests := flags.Int("max-tests", -1, "maximum number of selected tests")
	jsonOutput := flags.Bool("json", false, "write the selection report as JSON")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, usage)
			return err
		}
		return err
	}
	if flags.NArg() != 1 || *maxTests < 0 {
		return errors.New(usage)
	}

	file, err := os.Open(flags.Arg(0))
	if err != nil {
		return err
	}
	defer file.Close()

	input, err := history.Read(file)
	if err != nil {
		return err
	}
	report, err := selector.Select(input, *maxTests)
	if err != nil {
		return err
	}
	if *jsonOutput {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	return printReport(out, report)
}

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
