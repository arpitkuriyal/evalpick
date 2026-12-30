// Package history turns a versioned JSON file into baseline-to-candidate
// comparisons that the selector can use.
package history

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Limit the size of history accepted from files or other readers.
const maxBytes = 16 << 20

// IDs match the same case across runs and are printed in reports. Restrict
// them to short, plain identifiers so whitespace or control characters
// cannot alter the output.
var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// Outcome is the status recorded by the evaluation runner for a single case.
type Outcome string

const (
	Pass    Outcome = "pass"
	Fail    Outcome = "fail" // The case ran and its assertion failed.
	Skipped Outcome = "skipped"
	Error   Outcome = "error" // The runner could not produce a verdict.
)

// result is one case outcome inside a run. CaseID is the join key between runs.
type result struct {
	CaseID  string  `json:"case_id"`
	Outcome Outcome `json:"outcome"`
}

// run groups results from one evaluation. A run with an empty BaselineID can
// serve as a reference without producing a candidate comparison of its own.
type run struct {
	ID             string    `json:"id"`
	BaselineID     string    `json:"baseline_id,omitempty"`
	DatasetVersion string    `json:"dataset_version"`        // Identifies the cases and their expected outputs.
	GraderVersion  string    `json:"grader_version"`         // Identifies the rules that score the outputs.
	StartedAt      time.Time `json:"started_at,omitempty"`   // When the suite would have been chosen.
	AvailableAt    time.Time `json:"available_at,omitempty"` // When the run's results could first inform a later choice.
	Results        []result  `json:"results"`
}

// CaseMetadata labels individual regressions for the backtest report.
type CaseMetadata struct {
	Category string `json:"category"`
	Severity string `json:"severity"`
}

// document matches the JSON on disk. Cases defines the expected case IDs, so
// comparisons can flag an omitted result even when both runs omit it.
type document struct {
	SchemaVersion int                     `json:"schema_version"`
	Cases         []string                `json:"cases"`
	MustRun       []string                `json:"must_run"`
	Runs          []run                   `json:"runs"`
	CaseMetadata  map[string]CaseMetadata `json:"case_metadata,omitempty"`
}

// Change describes one candidate run compared with its declared baseline.
// A run can have confirmed regressions and unknown results at the same time.
type Change struct {
	ID               string   // Candidate run ID, used to count coverage once per change.
	RegressedCaseIDs []string // Cases that passed on the baseline and failed on the candidate.
	UnknownCaseIDs   []string // Cases without a usable outcome on at least one side.
	FailedCaseIDs    []string // All candidate assertion failures, including existing failures.
	DatasetVersion   string
	GraderVersion    string
	StartedAt        time.Time
	AvailableAt      time.Time
}

// History holds validated case IDs, labels, and candidate comparisons.
type History struct {
	MustRun      []string // Cases that use a budget slot regardless of past coverage.
	Changes      []Change // File order for Read, availability order for ReadTimeline.
	CaseIDs      []string // The full case pool, sorted by ID.
	CaseMetadata map[string]CaseMetadata
}

// Read validates one JSON history document and compares candidate runs with their baselines.
func Read(reader io.Reader) (History, error) {
	doc, err := readDocument(reader)
	if err != nil {
		return History{}, err
	}
	return doc.compareRuns(false)
}

// ReadTimeline requires evaluation times and orders runs by result availability.
// The selection-only command still accepts older files without timestamps.
func ReadTimeline(reader io.Reader) (History, error) {
	doc, err := readDocument(reader)
	if err != nil {
		return History{}, err
	}
	for _, run := range doc.Runs {
		if run.AvailableAt.IsZero() {
			return History{}, fmt.Errorf("run %q requires available_at for backtesting", run.ID)
		}
		if run.BaselineID != "" && (run.StartedAt.IsZero() || run.AvailableAt.Before(run.StartedAt)) {
			return History{}, fmt.Errorf("candidate %q requires started_at at or before available_at", run.ID)
		}
	}
	slices.SortStableFunc(doc.Runs, func(a, b run) int {
		if order := a.AvailableAt.Compare(b.AvailableAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return doc.compareRuns(true)
}

func readDocument(reader io.Reader) (document, error) {
	// Read one extra byte to distinguish a file at the limit from one over it.
	input := &io.LimitedReader{R: reader, N: maxBytes + 1}
	decoder := json.NewDecoder(input)
	// Reject typos in field names instead of silently dropping data.
	decoder.DisallowUnknownFields()

	var doc document
	if err := decoder.Decode(&doc); err != nil {
		if input.N == 0 {
			return document{}, fmt.Errorf("history exceeds %d bytes", maxBytes)
		}
		return document{}, fmt.Errorf("decode history: %w", err)
	}
	// After decoding the first document, only trailing whitespace is allowed.
	// A second decode should reach EOF without finding another JSON value.
	err := decoder.Decode(new(json.RawMessage))
	if input.N == 0 {
		return document{}, fmt.Errorf("history exceeds %d bytes", maxBytes)
	}
	if err != io.EOF {
		return document{}, fmt.Errorf("history must contain exactly one JSON document")
	}
	return doc, nil
}

// compareRuns indexes runs in input order so candidates can refer only to earlier baselines.
func (doc document) compareRuns(chronological bool) (History, error) {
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
	// A typo in must_run would otherwise reserve a slot for a nonexistent test.
	for _, id := range doc.MustRun {
		if _, exists := cases[id]; !exists {
			return History{}, fmt.Errorf("must-run case %q is outside the case list", id)
		}
	}
	for id, labels := range doc.CaseMetadata {
		if _, exists := cases[id]; !exists {
			return History{}, fmt.Errorf("metadata references unknown case ID %q", id)
		}
		if !validID.MatchString(labels.Category) || !validID.MatchString(labels.Severity) {
			return History{}, fmt.Errorf("case %q requires plain category and severity identifiers", id)
		}
	}

	type recordedRun struct {
		run
		outcomes map[string]Outcome
	}
	// previous maps each validated run ID to its versions and outcomes, which
	// a later candidate uses to find its declared baseline.
	previous := make(map[string]recordedRun, len(doc.Runs))
	// Sort a copy so reported case IDs are stable even if the input list is reordered.
	caseIDs := slices.Clone(doc.Cases)
	slices.Sort(caseIDs)
	history := History{MustRun: doc.MustRun, CaseIDs: caseIDs, CaseMetadata: doc.CaseMetadata}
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
			if chronological && !baseline.AvailableAt.Before(current.StartedAt) {
				return History{}, fmt.Errorf("run %q baseline %q must be available before the candidate starts", current.ID, baseline.ID)
			}
			// A changed fixture or grading rule can turn a pass into a fail on
			// its own. Require matching versions before comparing the outcomes.
			if current.DatasetVersion != baseline.DatasetVersion || current.GraderVersion != baseline.GraderVersion {
				return History{}, fmt.Errorf("run %q and baseline %q have incompatible dataset or grader versions", current.ID, baseline.ID)
			}
			history.Changes = append(history.Changes, compare(current, caseIDs, baseline.outcomes, outcomes))
		}
		// Store the run after validation so it can serve as a later baseline.
		previous[current.ID] = recordedRun{run: current, outcomes: outcomes}
	}
	return history, nil
}

// indexIDs validates a list and makes a set for membership checks. kind names
// the list in errors so the caller can find the field that needs correcting.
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
		// Duplicate rows could give the same case two different verdicts.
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

// compare walks the expected cases so omitted rows are recorded as unknown.
// A failure that was already present on the baseline adds no regression coverage.
func compare(current run, caseIDs []string, baseline, candidate map[string]Outcome) Change {
	change := Change{
		ID:             current.ID,
		DatasetVersion: current.DatasetVersion,
		GraderVersion:  current.GraderVersion,
		StartedAt:      current.StartedAt,
		AvailableAt:    current.AvailableAt,
	}
	for _, caseID := range caseIDs {
		before, after := baseline[caseID], candidate[caseID]
		// The previous-failures strategy uses the candidate's actual failures,
		// even when a failure also existed on its baseline.
		if after == Fail {
			change.FailedCaseIDs = append(change.FailedCaseIDs, caseID)
		}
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

// known reports whether the grader produced a usable pass or fail verdict.
func known(outcome Outcome) bool {
	return outcome == Pass || outcome == Fail
}
