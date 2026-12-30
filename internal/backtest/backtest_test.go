package backtest

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/arpitkuriyal/evalpick/internal/history"
)

func TestRunExcludesHeldOutAndOverlappingResults(t *testing.T) {
	at := func(hour int) time.Time {
		return time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)
	}
	// The overlap result ties the target's start time. It cannot be used
	// until the later decision, when it can affect the suite.
	input := history.History{
		CaseIDs: []string{"a", "b", "c", "required"},
		MustRun: []string{"required"},
		Changes: []history.Change{
			{ID: "earlier", StartedAt: at(1), AvailableAt: at(2), RegressedCaseIDs: []string{"b"}, FailedCaseIDs: []string{"a", "b"}},
			{ID: "overlap", StartedAt: at(3), AvailableAt: at(4), RegressedCaseIDs: []string{"a"}, FailedCaseIDs: []string{"a"}},
			{ID: "target", StartedAt: at(4), AvailableAt: at(5), RegressedCaseIDs: []string{"a"}, FailedCaseIDs: []string{"a"}},
			{ID: "later", StartedAt: at(6), AvailableAt: at(7)},
		},
	}
	first, err := Run(input, []int{2})
	if err != nil {
		t.Fatal(err)
	}
	strategies := first.Budgets[0].Strategies
	target := strategies[0].Steps[1]
	if target.ChangeID != "target" || target.PriorChanges != 1 || target.PreviousChangeID != "earlier" ||
		!slices.Equal(target.SelectedCaseIDs, []string{"required", "b"}) || len(target.MissedCases) != 1 {
		t.Fatalf("unexpected held-out replay: %+v", target)
	}
	if previous := strategies[1].Steps[1]; !slices.Equal(previous.SelectedCaseIDs, []string{"required", "a"}) {
		t.Fatalf("previous failures should include the earlier run's existing failure: %+v", previous)
	}
	if later := strategies[0].Steps[2]; !slices.Equal(later.SelectedCaseIDs, []string{"required", "a"}) {
		t.Fatalf("later selection should now use overlap and target: %+v", later)
	}

	// Editing the target's outcomes changes the score but none of the
	// strategies can use the new outcomes to pick the target's own suite.
	input.Changes[2].RegressedCaseIDs = []string{"b"}
	input.Changes[2].FailedCaseIDs = []string{"b"}
	second, err := Run(input, []int{2})
	if err != nil {
		t.Fatal(err)
	}
	for i, strategy := range second.Budgets[0].Strategies {
		if !slices.Equal(strategy.Steps[1].SelectedCaseIDs, strategies[i].Steps[1].SelectedCaseIDs) {
			t.Fatalf("held-out outcomes changed %s selection", strategy.Name)
		}
	}
	if got := second.Budgets[0].Strategies[0].Steps[1].CaughtCaseIDs; !slices.Equal(got, []string{"b"}) {
		t.Fatalf("changed target should now be caught, got %v", got)
	}
}

func TestRunBudgetsAndVersionWarmup(t *testing.T) {
	input := history.History{
		CaseIDs: []string{"a", "required"},
		MustRun: []string{"required"},
		Changes: []history.Change{
			{ID: "old", DatasetVersion: "old", AvailableAt: time.Unix(1, 0)},
			{ID: "new", DatasetVersion: "new", StartedAt: time.Unix(2, 0), AvailableAt: time.Unix(3, 0)},
			{ID: "later", DatasetVersion: "new", StartedAt: time.Unix(4, 0), AvailableAt: time.Unix(5, 0),
				RegressedCaseIDs: []string{"a"}, UnknownCaseIDs: []string{"required"}},
		},
	}
	for _, budget := range []int{-1, 0, 3} {
		if _, err := Run(input, []int{budget}); err == nil {
			t.Fatalf("expected error for budget %d", budget)
		}
	}
	report, err := Run(input, []int{2, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Budgets) != 2 || !report.SparseHistory || report.ScoredChanges != 1 ||
		!slices.Equal(report.WarmupChangeIDs, []string{"old", "new"}) {
		t.Fatalf("unexpected budget or warmup report: %+v", report)
	}
	for i, strategy := range report.Budgets[0].Strategies {
		small, large := strategy.Steps[0], report.Budgets[1].Strategies[i].Steps[0]
		if strategy.MissedChanges != 1 || len(small.SelectedUnknownCaseIDs) != 1 ||
			!slices.Equal(small.SelectedCaseIDs, []string{"required"}) ||
			!slices.Equal(large.SelectedCaseIDs, []string{"required", "a"}) ||
			!slices.Equal(large.AddedCaseIDs, []string{"a"}) {
			t.Fatalf("unexpected budget comparison for %s: %+v / %+v", strategy.Name, small, large)
		}
	}
	repeated, err := Run(input, []int{1, 2})
	if err != nil || !reflect.DeepEqual(report, repeated) {
		t.Fatalf("expected repeatable comparison, got %v", err)
	}
}
