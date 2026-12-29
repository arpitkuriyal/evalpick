// Package selector chooses a suite within a test-count budget and explains
// how that suite would have performed on historical changes.
package selector

import (
	"fmt"
	"slices"

	"github.com/arpitkuriyal/evalpick/internal/history"
)

// Pick records why a case was selected and which changes it uniquely added at that step.
type Pick struct {
	CaseID         string   `json:"case_id"`
	Reason         string   `json:"reason"`                  // Required by configuration or chosen for coverage.
	NewlyCaughtIDs []string `json:"newly_caught_change_ids"` // Changes first covered by this pick.
}

// ChangeCases links one reported change to the case IDs that explain it.
type ChangeCases struct {
	ChangeID string   `json:"change_id"`
	CaseIDs  []string `json:"case_ids"`
}

// Report summarizes historical coverage and keeps incomplete comparisons visible.
type Report struct {
	MaxTests         int           `json:"max_tests"`
	Selected         []Pick        `json:"selected"`          // Picks in selection order.
	RegressedChanges int           `json:"regressed_changes"` // Changes with at least one confirmed regression.
	CaughtChanges    int           `json:"caught_changes"`    // Regressing changes covered by at least one pick.
	Missed           []ChangeCases `json:"missed"`            // Confirmed regressions the suite would miss, with the cases that caught them.
	Incomplete       []ChangeCases `json:"incomplete"`        // Changes with unknown comparisons, with the affected cases.
}

// Select includes must-run cases first, then picks the case that catches the
// most uncovered changes at each step. The budget is a ceiling, so the suite
// can be smaller when every remaining case would add zero coverage.
func Select(input history.History, maxTests int) (Report, error) {
	// A zero budget is valid when no tests are required. It shows what would
	// happen if the team ran an empty suite.
	if maxTests < 0 {
		return Report{}, fmt.Errorf("max-tests must be nonnegative")
	}
	if maxTests < len(input.MustRun) {
		return Report{}, fmt.Errorf("budget of %d cannot fit %d must-run cases", maxTests, len(input.MustRun))
	}

	// Initialize report lists so empty lists encode as [] in JSON.
	report := Report{
		MaxTests:   maxTests,
		Selected:   []Pick{},
		Missed:     []ChangeCases{},
		Incomplete: []ChangeCases{},
	}
	// History is grouped by change. Reverse it here so we can ask which changes
	// a given case caught. For example, duplicate_charge maps to change-a and
	// change-b in the fixture.
	changesByCase := make(map[string][]string)
	for _, change := range input.Changes {
		for _, id := range change.RegressedCaseIDs {
			changesByCase[id] = append(changesByCase[id], change.ID)
		}
	}
	// covered is a set of change IDs already caught by the partial suite.
	// Once duplicate_charge covers change-a, refund_request gets no credit for
	// that same change.
	covered := make(map[string]bool)
	// Use the same update for required and greedy picks so both count toward
	// the budget and record exactly which changes they added.
	addPick := func(id, reason string) {
		pick := Pick{CaseID: id, Reason: reason, NewlyCaughtIDs: []string{}}
		for _, changeID := range changesByCase[id] {
			if !covered[changeID] {
				covered[changeID] = true
				pick.NewlyCaughtIDs = append(pick.NewlyCaughtIDs, changeID)
			}
		}
		report.Selected = append(report.Selected, pick)
		delete(changesByCase, id) // Remove the case from the pool of possible future picks.
	}

	// Sort a copy so required picks have a stable order and the input is preserved.
	mustRun := slices.Clone(input.MustRun)
	slices.Sort(mustRun)
	for _, id := range mustRun {
		addPick(id, "must-run")
	}
	for len(report.Selected) < maxTests {
		id := bestCase(changesByCase, covered)
		if id == "" {
			break
		}
		addPick(id, "historical coverage")
	}

	// Coverage counts distinct candidate changes. Multiple failing cases for
	// one candidate still count as one change.
	report.CaughtChanges = len(covered)
	for _, change := range input.Changes {
		if len(change.RegressedCaseIDs) > 0 {
			report.RegressedChanges++
			if !covered[change.ID] {
				report.Missed = append(report.Missed, ChangeCases{change.ID, change.RegressedCaseIDs})
			}
		}
		// A change can be covered by one case and have an unknown result on
		// another, so record incomplete comparisons independently of coverage.
		if len(change.UnknownCaseIDs) > 0 {
			report.Incomplete = append(report.Incomplete, ChangeCases{change.ID, change.UnknownCaseIDs})
		}
	}
	return report, nil
}

// bestCase scores each remaining case against the current set of covered changes.
// An empty ID means every remaining case adds zero coverage.
func bestCase(changesByCase map[string][]string, covered map[string]bool) string {
	bestID, bestCount := "", 0
	for id, changes := range changesByCase {
		count := 0 // The number of additional changes this case would catch now.
		for _, changeID := range changes {
			if !covered[changeID] {
				count++
			}
		}
		// Break ties by case ID because Go map iteration order can vary.
		if count > bestCount || (count > 0 && count == bestCount && id < bestID) {
			bestID, bestCount = id, count
		}
	}
	return bestID
}
