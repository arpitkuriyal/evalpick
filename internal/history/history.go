package history

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
)

// Limit the size of history accepted from files or other readers.
const maxBytes = 16 << 20

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type Outcome string

const (
	Pass    Outcome = "pass"
	Fail    Outcome = "fail"
	Skipped Outcome = "skipped"
	Error   Outcome = "error"
)

type result struct {
	CaseID  string  `json:"case_id"`
	Outcome Outcome `json:"outcome"`
}

type run struct {
	ID             string   `json:"id"`
	BaselineID     string   `json:"baseline_id,omitempty"`
	DatasetVersion string   `json:"dataset_version"`
	GraderVersion  string   `json:"grader_version"`
	Results        []result `json:"results"`
}

type document struct {
	SchemaVersion int      `json:"schema_version"`
	Cases         []string `json:"cases"`
	MustRun       []string `json:"must_run"`
	Runs          []run    `json:"runs"`
}

// Change describes one candidate run compared with its declared baseline.
// A run can have confirmed regressions and unknown results at the same time.
type Change struct {
	ID               string
	RegressedCaseIDs []string
	UnknownCaseIDs   []string
}

// History holds the comparison results the selector needs.
type History struct {
	MustRun []string
	Changes []Change
}

// Read validates one JSON history document and compares candidate runs with their baselines.
func Read(reader io.Reader) (History, error) {
	// Read one extra byte to distinguish a file at the limit from one over it.
	input := &io.LimitedReader{R: reader, N: maxBytes + 1}
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()

	var doc document
	if err := decoder.Decode(&doc); err != nil {
		if input.N == 0 {
			return History{}, fmt.Errorf("history exceeds %d bytes", maxBytes)
		}
		return History{}, fmt.Errorf("decode history: %w", err)
	}
	err := decoder.Decode(new(json.RawMessage))
	if input.N == 0 {
		return History{}, fmt.Errorf("history exceeds %d bytes", maxBytes)
	}
	if err != io.EOF {
		return History{}, fmt.Errorf("history must contain exactly one JSON document")
	}
	return doc.compareRuns()
}

// compareRuns indexes runs in input order so candidates can refer only to earlier baselines.
func (doc document) compareRuns() (History, error) {
	if doc.SchemaVersion != 1 {
		return History{}, fmt.Errorf("unsupported history schema version %d", doc.SchemaVersion)
	}
	cases, err := indexIDs(doc.Cases, "case")
	if err != nil {
		return History{}, err
	}
	if _, err := indexIDs(doc.MustRun, "must-run case"); err != nil {
		return History{}, err
	}
	for _, id := range doc.MustRun {
		if _, exists := cases[id]; !exists {
			return History{}, fmt.Errorf("must-run case %q is outside the case list", id)
		}
	}

	type recordedRun struct {
		run
		outcomes map[string]Outcome
	}
	previous := make(map[string]recordedRun, len(doc.Runs))
	caseIDs := slices.Clone(doc.Cases)
	slices.Sort(caseIDs)
	history := History{MustRun: doc.MustRun}
	for _, current := range doc.Runs {
		if !validID.MatchString(current.ID) {
			return History{}, fmt.Errorf("invalid run ID %q", current.ID)
		}
		if _, exists := previous[current.ID]; exists {
			return History{}, fmt.Errorf("duplicate run ID %q", current.ID)
		}
		if current.DatasetVersion == "" || current.GraderVersion == "" {
			return History{}, fmt.Errorf("run %q requires dataset_version and grader_version", current.ID)
		}
		outcomes, err := current.indexOutcomes(cases)
		if err != nil {
			return History{}, err
		}
		if current.BaselineID != "" {
			baseline, exists := previous[current.BaselineID]
			if !exists {
				return History{}, fmt.Errorf("run %q must reference an earlier baseline, got %q", current.ID, current.BaselineID)
			}
			if current.DatasetVersion != baseline.DatasetVersion || current.GraderVersion != baseline.GraderVersion {
				return History{}, fmt.Errorf("run %q and baseline %q have incompatible dataset or grader versions", current.ID, baseline.ID)
			}
			history.Changes = append(history.Changes, compare(current.ID, caseIDs, baseline.outcomes, outcomes))
		}
		previous[current.ID] = recordedRun{run: current, outcomes: outcomes}
	}
	return history, nil
}

func indexIDs(ids []string, kind string) (map[string]struct{}, error) {
	index := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if !validID.MatchString(id) {
			return nil, fmt.Errorf("invalid %s ID %q", kind, id)
		}
		if _, exists := index[id]; exists {
			return nil, fmt.Errorf("duplicate %s ID %q", kind, id)
		}
		index[id] = struct{}{}
	}
	return index, nil
}

// indexOutcomes uses stable case IDs so reordering result rows cannot change a comparison.
func (current run) indexOutcomes(cases map[string]struct{}) (map[string]Outcome, error) {
	outcomes := make(map[string]Outcome, len(current.Results))
	for _, result := range current.Results {
		if _, exists := cases[result.CaseID]; !exists {
			return nil, fmt.Errorf("run %q contains unknown case ID %q", current.ID, result.CaseID)
		}
		if _, exists := outcomes[result.CaseID]; exists {
			return nil, fmt.Errorf("run %q has duplicate results for case %q", current.ID, result.CaseID)
		}
		switch result.Outcome {
		case Pass, Fail, Skipped, Error:
			outcomes[result.CaseID] = result.Outcome
		default:
			return nil, fmt.Errorf("run %q has invalid outcome %q for case %q", current.ID, result.Outcome, result.CaseID)
		}
	}
	return outcomes, nil
}

func compare(id string, caseIDs []string, baseline, candidate map[string]Outcome) Change {
	change := Change{ID: id}
	for _, caseID := range caseIDs {
		before, after := baseline[caseID], candidate[caseID]
		switch {
		// A missing map entry has the zero value. It is unknown, just like a skip or error.
		case !known(before) || !known(after):
			change.UnknownCaseIDs = append(change.UnknownCaseIDs, caseID)
		case before == Pass && after == Fail:
			change.RegressedCaseIDs = append(change.RegressedCaseIDs, caseID)
		}
	}
	return change
}

func known(outcome Outcome) bool {
	return outcome == Pass || outcome == Fail
}
