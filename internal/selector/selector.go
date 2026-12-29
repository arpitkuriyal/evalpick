package selector

import (
	"fmt"
	"slices"

	"github.com/arpitkuriyal/evalpick/internal/history"
)

// Pick records why a case was selected and which changes it uniquely added at that step.
type Pick struct {
	CaseID         string   `json:"case_id"`
	Reason         string   `json:"reason"`
	NewlyCaughtIDs []string `json:"newly_caught_change_ids"`
}

type ChangeCases struct {
	ChangeID string   `json:"change_id"`
	CaseIDs  []string `json:"case_ids"`
}

// Report summarizes historical coverage and keeps incomplete comparisons visible.
type Report struct {
	MaxTests         int           `json:"max_tests"`
	Selected         []Pick        `json:"selected"`
	RegressedChanges int           `json:"regressed_changes"`
	CaughtChanges    int           `json:"caught_changes"`
	Missed           []ChangeCases `json:"missed"`
	Incomplete       []ChangeCases `json:"incomplete"`
}

// Select includes must-run cases first, then greedily adds cases with new historical coverage.
func Select(input history.History, maxTests int) (Report, error) {
	if maxTests < 0 {
		return Report{}, fmt.Errorf("max-tests must be nonnegative")
	}
	if maxTests < len(input.MustRun) {
		return Report{}, fmt.Errorf("budget of %d cannot fit %d must-run cases", maxTests, len(input.MustRun))
	}

	report := Report{
		MaxTests:   maxTests,
		Selected:   []Pick{},
		Missed:     []ChangeCases{},
		Incomplete: []ChangeCases{},
	}
	// Index each case by the changes it caught so the greedy step can count its gain.
	changesByCase := make(map[string][]string)
	for _, change := range input.Changes {
		for _, id := range change.RegressedCaseIDs {
			changesByCase[id] = append(changesByCase[id], change.ID)
		}
	}
	// Count each change once, even when several selected cases caught it.
	covered := make(map[string]bool)
	addPick := func(id, reason string) {
		pick := Pick{CaseID: id, Reason: reason, NewlyCaughtIDs: []string{}}
		for _, changeID := range changesByCase[id] {
			if !covered[changeID] {
				covered[changeID] = true
				pick.NewlyCaughtIDs = append(pick.NewlyCaughtIDs, changeID)
			}
		}
		report.Selected = append(report.Selected, pick)
		delete(changesByCase, id)
	}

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

	report.CaughtChanges = len(covered)
	for _, change := range input.Changes {
		if len(change.RegressedCaseIDs) > 0 {
			report.RegressedChanges++
			if !covered[change.ID] {
				report.Missed = append(report.Missed, ChangeCases{change.ID, change.RegressedCaseIDs})
			}
		}
		if len(change.UnknownCaseIDs) > 0 {
			report.Incomplete = append(report.Incomplete, ChangeCases{change.ID, change.UnknownCaseIDs})
		}
	}
	return report, nil
}

// bestCase returns an empty ID when every remaining case adds zero coverage.
func bestCase(changesByCase map[string][]string, covered map[string]bool) string {
	bestID, bestCount := "", 0
	for id, changes := range changesByCase {
		count := 0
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
