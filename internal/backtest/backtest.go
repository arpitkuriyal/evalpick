// Package backtest replays test selection against changes whose results were
// still unavailable when the suite would have been chosen.
package backtest

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"time"

	"github.com/arpitkuriyal/evalpick/internal/history"
	"github.com/arpitkuriyal/evalpick/internal/selector"
)

// Below this count the report flags the sample as sparse. This is a warning
// for reviewers, rather than a claim that five changes establish reliability.
const sparseThreshold = 5

var randomSeeds = [...]uint64{1, 2, 3}

type CaseMiss struct {
	CaseID   string `json:"case_id"`
	Category string `json:"category"`
	Severity string `json:"severity"`
}

type Step struct {
	ChangeID               string     `json:"change_id"`
	StartedAt              time.Time  `json:"started_at"`
	PriorChanges           int        `json:"prior_changes"`
	PreviousChangeID       string     `json:"previous_change_id"`
	SelectedCaseIDs        []string   `json:"selected_case_ids"`
	AddedCaseIDs           []string   `json:"added_case_ids,omitempty"`
	CaughtCaseIDs          []string   `json:"caught_case_ids"`
	MissedCases            []CaseMiss `json:"missed_cases"`
	SelectedUnknownCaseIDs []string   `json:"selected_unknown_case_ids"`
}

type Strategy struct {
	Name             string         `json:"name"`
	Seed             uint64         `json:"seed,omitempty"`
	CaughtChanges    int            `json:"caught_changes"`
	MissedChanges    int            `json:"missed_changes"`
	MissesByCategory map[string]int `json:"misses_by_category"`
	MissesBySeverity map[string]int `json:"misses_by_severity"`
	Steps            []Step         `json:"steps"`
}

type BudgetReport struct {
	MaxTests   int        `json:"max_tests"`
	Strategies []Strategy `json:"strategies"`
}

type Report struct {
	ScoredChanges     int                    `json:"scored_changes"`
	RegressingChanges int                    `json:"regressing_changes"`
	SparseHistory     bool                   `json:"sparse_history"`
	SparseBelow       int                    `json:"sparse_below_regressing_changes"`
	WarmupChangeIDs   []string               `json:"warmup_change_ids"`
	Incomplete        []selector.ChangeCases `json:"incomplete"`
	Budgets           []BudgetReport         `json:"budgets"`
}

type versions struct {
	dataset string
	grader  string
}

// Run compares strategies under the same case pool, required cases and exact
// budgets. input comes from history.ReadTimeline, which orders results by
// availability so each version group can be sliced at the decision time.
func Run(input history.History, budgets []int) (Report, error) {
	budgets = slices.Clone(budgets)
	slices.Sort(budgets)
	budgets = slices.Compact(budgets)
	if len(budgets) == 0 {
		return Report{}, fmt.Errorf("at least one backtest budget is required")
	}
	for _, budget := range budgets {
		if budget < 0 || budget < len(input.MustRun) || budget > len(input.CaseIDs) {
			return Report{}, fmt.Errorf("budget %d must be between %d must-run cases and %d total cases",
				budget, len(input.MustRun), len(input.CaseIDs))
		}
	}

	report := newReport(budgets)
	maxBudget := budgets[len(budgets)-1]
	byVersion := make(map[versions][]history.Change)
	for _, change := range input.Changes {
		key := versions{change.DatasetVersion, change.GraderVersion}
		byVersion[key] = append(byVersion[key], change)
	}

	// Replay decisions in start order. Result order may differ when two
	// evaluations overlap and the second one finishes first.
	targets := slices.Clone(input.Changes)
	slices.SortStableFunc(targets, func(a, b history.Change) int {
		return a.StartedAt.Compare(b.StartedAt)
	})
	for _, target := range targets {
		if len(target.UnknownCaseIDs) > 0 {
			report.Incomplete = append(report.Incomplete, selector.ChangeCases{
				ChangeID: target.ID, CaseIDs: target.UnknownCaseIDs,
			})
		}

		compatible := byVersion[versions{target.DatasetVersion, target.GraderVersion}]
		// Stop at the first result at or after the decision time. Ties are
		// excluded because a timestamp alone cannot prove which happened first.
		cutoff := sort.Search(len(compatible), func(i int) bool {
			return !compatible[i].AvailableAt.Before(target.StartedAt)
		})
		if cutoff == 0 {
			report.WarmupChangeIDs = append(report.WarmupChangeIDs, target.ID)
			continue
		}
		prior := compatible[:cutoff]
		orders, err := buildOrders(input, prior, maxBudget)
		if err != nil {
			return Report{}, err
		}
		report.ScoredChanges++
		if len(target.RegressedCaseIDs) > 0 {
			report.RegressingChanges++
		}

		// All smaller budgets use prefixes of the same order. AddedCaseIDs
		// shows exactly what changed since the preceding requested budget.
		previousBudget := 0
		for i := range report.Budgets {
			budget := &report.Budgets[i]
			for j, order := range orders {
				step := score(target, input.CaseMetadata, order[:budget.MaxTests], prior)
				if i > 0 {
					step.AddedCaseIDs = order[previousBudget:budget.MaxTests]
				}
				budget.Strategies[j].record(step)
			}
			previousBudget = budget.MaxTests
		}
	}
	report.SparseHistory = report.RegressingChanges < report.SparseBelow
	return report, nil
}

func newReport(budgets []int) Report {
	report := Report{
		SparseBelow: sparseThreshold, WarmupChangeIDs: []string{},
		Incomplete: []selector.ChangeCases{}, Budgets: make([]BudgetReport, 0, len(budgets)),
	}
	for _, budget := range budgets {
		strategies := []Strategy{newStrategy("eval_diet", 0), newStrategy("previous_failures", 0)}
		for _, seed := range randomSeeds {
			strategies = append(strategies, newStrategy("random", seed))
		}
		report.Budgets = append(report.Budgets, BudgetReport{MaxTests: budget, Strategies: strategies})
	}
	return report
}

func newStrategy(name string, seed uint64) Strategy {
	return Strategy{
		Name: name, Seed: seed, Steps: []Step{},
		MissesByCategory: make(map[string]int), MissesBySeverity: make(map[string]int),
	}
}

// buildOrders first ranks cases using each strategy's own rule. If a strategy
// has fewer preferred cases than the budget, it fills the free slots from
// the same shuffled case pool used by random seed 1. This gives all strategies
// equal-sized suites without giving either heuristic extra information.
func buildOrders(input history.History, prior []history.Change, budget int) ([][]string, error) {
	selection, err := selector.Select(history.History{MustRun: input.MustRun, Changes: prior}, budget)
	if err != nil {
		return nil, err
	}
	greedy := make([]string, 0, len(selection.Selected))
	for _, pick := range selection.Selected {
		greedy = append(greedy, pick.CaseID)
	}
	required := slices.Clone(input.MustRun)
	slices.Sort(required)

	// The second PCG seed varies with available history. It is known at
	// decision time, so changing the held-out outcomes cannot alter a suite.
	shuffled := make([][]string, 0, len(randomSeeds))
	for _, seed := range randomSeeds {
		pool := slices.Clone(input.CaseIDs)
		rng := rand.New(rand.NewPCG(seed, uint64(len(prior))))
		rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		shuffled = append(shuffled, pool)
	}
	orders := [][]string{
		fill(budget, greedy, shuffled[0]),
		fill(budget, required, prior[len(prior)-1].FailedCaseIDs, shuffled[0]),
	}
	for _, pool := range shuffled {
		orders = append(orders, fill(budget, required, pool))
	}
	return orders, nil
}

// fill walks priority groups in order and adds each case at most once. A
// must-run case that also failed in the last run still uses only one slot.
func fill(budget int, groups ...[]string) []string {
	selected := make([]string, 0, budget)
	seen := make(map[string]bool, budget)
	for _, group := range groups {
		for _, id := range group {
			if len(selected) == budget {
				return selected
			}
			if !seen[id] {
				selected = append(selected, id)
				seen[id] = true
			}
		}
	}
	return selected
}

// score reads the held-out outcomes only after selection. A suite may flag a
// change through one case while missing other confirmed failures on it.
func score(target history.Change, labels map[string]history.CaseMetadata, selected []string, prior []history.Change) Step {
	step := Step{
		ChangeID: target.ID, StartedAt: target.StartedAt, PriorChanges: len(prior),
		PreviousChangeID: prior[len(prior)-1].ID, SelectedCaseIDs: selected,
		CaughtCaseIDs: []string{}, MissedCases: []CaseMiss{}, SelectedUnknownCaseIDs: []string{},
	}
	inSuite := make(map[string]bool, len(selected))
	for _, id := range selected {
		inSuite[id] = true
	}
	for _, id := range target.RegressedCaseIDs {
		if inSuite[id] {
			step.CaughtCaseIDs = append(step.CaughtCaseIDs, id)
		} else {
			label, ok := labels[id]
			if !ok {
				label = history.CaseMetadata{Category: "unlabeled", Severity: "unlabeled"}
			}
			step.MissedCases = append(step.MissedCases, CaseMiss{id, label.Category, label.Severity})
		}
	}
	for _, id := range target.UnknownCaseIDs {
		if inSuite[id] {
			step.SelectedUnknownCaseIDs = append(step.SelectedUnknownCaseIDs, id)
		}
	}
	return step
}

func (strategy *Strategy) record(step Step) {
	if len(step.CaughtCaseIDs) > 0 {
		strategy.CaughtChanges++
	} else if len(step.MissedCases) > 0 {
		strategy.MissedChanges++
	}
	// Count individual failures here, including failures on a flagged PR.
	for _, miss := range step.MissedCases {
		strategy.MissesByCategory[miss.Category]++
		strategy.MissesBySeverity[miss.Severity]++
	}
	strategy.Steps = append(strategy.Steps, step)
}
