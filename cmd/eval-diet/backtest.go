package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/arpitkuriyal/evalpick/internal/backtest"
	"github.com/arpitkuriyal/evalpick/internal/history"
)

const backtestUsage = "eval-diet backtest --max-tests N[,N...] [--json] HISTORY.json"

func runBacktest(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("backtest", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	budgetList := flags.String("max-tests", "", "one or more test budgets separated by commas")
	jsonOutput := flags.Bool("json", false, "write the backtest report as JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, "Usage:", backtestUsage)
			return err
		}
		return err
	}
	if flags.NArg() != 1 || *budgetList == "" {
		return fmt.Errorf("usage: %s", backtestUsage)
	}
	var budgets []int
	for _, value := range strings.Split(*budgetList, ",") {
		budget, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("invalid test budget %q", value)
		}
		budgets = append(budgets, budget)
	}

	file, err := os.Open(flags.Arg(0))
	if err != nil {
		return err
	}
	defer file.Close()

	input, err := history.ReadTimeline(file)
	if err != nil {
		return err
	}
	report, err := backtest.Run(input, budgets)
	if err != nil {
		return err
	}
	if *jsonOutput {
		return writeJSON(out, report)
	}
	return printBacktest(out, report)
}

// printBacktest leads with the aggregate comparison, then shows the cases
// behind each strategy's numbers so a reviewer can investigate a miss.
func printBacktest(out io.Writer, report backtest.Report) error {
	var text strings.Builder
	fmt.Fprintf(&text, "Scored %d changes, %d with confirmed regressions.\n", report.ScoredChanges, report.RegressingChanges)
	if report.SparseHistory {
		fmt.Fprintf(&text, "Sparse history: fewer than %d scored regressing changes.\n", report.SparseBelow)
	}
	if len(report.WarmupChangeIDs) > 0 {
		fmt.Fprintf(&text, "Skipped without earlier comparable results: %s\n", strings.Join(report.WarmupChangeIDs, ", "))
	}
	for _, change := range report.Incomplete {
		fmt.Fprintf(&text, "Incomplete results for %s: %s\n", change.ChangeID, strings.Join(change.CaseIDs, ", "))
	}
	for _, budget := range report.Budgets {
		fmt.Fprintf(&text, "\nBudget %d\n", budget.MaxTests)
		for _, strategy := range budget.Strategies {
			label := map[string]string{"eval_diet": "Eval Diet", "previous_failures": "Previous failures", "random": "Random"}[strategy.Name]
			if strategy.Seed != 0 {
				label = fmt.Sprintf("%s seed %d", label, strategy.Seed)
			}
			fmt.Fprintf(&text, "  %s: caught %d/%d regressing changes, missed %d\n",
				label, strategy.CaughtChanges, report.RegressingChanges, strategy.MissedChanges)
			fmt.Fprintf(&text, "    Missed cases by severity: %s\n", countLabels(strategy.MissesBySeverity))
			fmt.Fprintf(&text, "    Missed cases by category: %s\n", countLabels(strategy.MissesByCategory))
			for _, step := range strategy.Steps {
				fmt.Fprintf(&text, "    %s (%d prior, latest %s) picked [%s]",
					step.ChangeID, step.PriorChanges, step.PreviousChangeID, strings.Join(step.SelectedCaseIDs, ", "))
				if len(step.AddedCaseIDs) > 0 {
					fmt.Fprintf(&text, ", added [%s]", strings.Join(step.AddedCaseIDs, ", "))
				}
				if len(step.CaughtCaseIDs) > 0 {
					fmt.Fprintf(&text, ", caught [%s]", strings.Join(step.CaughtCaseIDs, ", "))
				}
				for _, miss := range step.MissedCases {
					fmt.Fprintf(&text, ", missed %s (%s, %s)", miss.CaseID, miss.Severity, miss.Category)
				}
				if len(step.SelectedUnknownCaseIDs) > 0 {
					fmt.Fprintf(&text, ", selected cases with unknown results [%s]", strings.Join(step.SelectedUnknownCaseIDs, ", "))
				}
				fmt.Fprintln(&text)
			}
		}
	}
	_, err := io.WriteString(out, text.String())
	return err
}

func countLabels(counts map[string]int) string {
	if len(counts) == 0 {
		return "none"
	}
	var labels []string
	for _, label := range slices.Sorted(maps.Keys(counts)) {
		labels = append(labels, fmt.Sprintf("%s=%d", label, counts[label]))
	}
	return strings.Join(labels, ", ")
}
