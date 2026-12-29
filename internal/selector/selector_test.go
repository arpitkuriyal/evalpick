package selector

import (
	"reflect"
	"testing"

	"github.com/arpitkuriyal/evalpick/internal/history"
)

func TestSelect(t *testing.T) {
	// Billing and refund catch the same two changes, so they tie initially.
	// After either is selected, login is the only case that adds coverage.
	changes := []history.Change{
		{ID: "change-a", RegressedCaseIDs: []string{"billing", "refund"}},
		{ID: "change-b", RegressedCaseIDs: []string{"billing", "refund"}},
		{ID: "change-c", RegressedCaseIDs: []string{"login"}},
	}
	tests := []struct {
		name    string
		input   history.History
		budget  int
		picks   []string
		missed  []string
		wantErr bool
	}{
		{"ties and duplicate coverage", history.History{Changes: changes}, 5, []string{"billing", "login"}, nil, false},
		{"one slot", history.History{Changes: changes}, 1, []string{"billing"}, []string{"change-c"}, false},
		{"must-run covers changes first", history.History{Changes: changes, MustRun: []string{"refund"}}, 2, []string{"refund", "login"}, nil, false},
		{"must-run adds no coverage", history.History{Changes: changes, MustRun: []string{"shipping"}}, 2, []string{"shipping", "billing"}, []string{"change-c"}, false},
		{"budget too small", history.History{MustRun: []string{"shipping"}}, 0, nil, nil, true},
		{"zero budget", history.History{Changes: changes}, 0, nil, []string{"change-a", "change-b", "change-c"}, false},
		{"empty history", history.History{}, 2, nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := Select(tt.input, tt.budget)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected budget error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var picks, missed []string
			for _, pick := range report.Selected {
				picks = append(picks, pick.CaseID)
			}
			for _, change := range report.Missed {
				missed = append(missed, change.ChangeID)
			}
			if !reflect.DeepEqual(picks, tt.picks) || !reflect.DeepEqual(missed, tt.missed) {
				t.Fatalf("picks = %v, misses = %v; want %v, %v", picks, missed, tt.picks, tt.missed)
			}
			if report.CaughtChanges != len(tt.input.Changes)-len(tt.missed) {
				t.Fatalf("caught %d changes; report = %+v", report.CaughtChanges, report)
			}
		})
	}
}
