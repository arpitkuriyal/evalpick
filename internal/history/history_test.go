package history

import (
	"reflect"
	"strings"
	"testing"
)

func TestReadComparesOnlyKnownResults(t *testing.T) {
	// Only regression moves from an observed pass to an observed fail. The
	// other rows cover an existing failure and four ways to get an unknown.
	input := `{
	  "schema_version":1,
	  "cases":["regression","still_failing","missing","skipped","error","baseline_error"],
	  "runs":[
	    {"id":"base","dataset_version":"d1","grader_version":"g1","results":[
	      {"case_id":"regression","outcome":"pass"},
	      {"case_id":"still_failing","outcome":"fail"},
	      {"case_id":"missing","outcome":"pass"},
	      {"case_id":"skipped","outcome":"pass"},
	      {"case_id":"error","outcome":"pass"},
	      {"case_id":"baseline_error","outcome":"error"}
	    ]},
	    {"id":"change","baseline_id":"base","dataset_version":"d1","grader_version":"g1","results":[
	      {"case_id":"error","outcome":"error"},
	      {"case_id":"baseline_error","outcome":"fail"},
	      {"case_id":"skipped","outcome":"skipped"},
	      {"case_id":"still_failing","outcome":"fail"},
	      {"case_id":"regression","outcome":"fail"}
	    ]}
	  ]
	}`
	got, err := Read(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{{
		ID:               "change",
		RegressedCaseIDs: []string{"regression"},
		UnknownCaseIDs:   []string{"baseline_error", "error", "missing", "skipped"},
	}}
	if !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("changes = %+v, want %+v", got.Changes, want)
	}
}

func TestReadRejectsInvalidHistory(t *testing.T) {
	// Start from one valid document, then change one field per test so each
	// error can be traced to a specific validation rule.
	const input = `{"schema_version":1,"cases":["ticket"],"must_run":["ticket"],"runs":[
	  {"id":"base","dataset_version":"d1","grader_version":"g1","results":[]},
	  {"id":"change","baseline_id":"base","dataset_version":"d1","grader_version":"g1",
	   "results":[{"case_id":"ticket","outcome":"pass"}]}
	]}`
	tests := []struct{ name, from, to, want string }{
		{"schema", `"schema_version":1`, `"schema_version":2`, "unsupported history schema"},
		{"duplicate case", `"cases":["ticket"]`, `"cases":["ticket","ticket"]`, "duplicate case ID"},
		{"must-run", `"must_run":["ticket"]`, `"must_run":["unknown"]`, "outside the case list"},
		{"baseline", `"baseline_id":"base"`, `"baseline_id":"change"`, "earlier baseline"},
		{"grader", `"grader_version":"g1","results":[]`, `"grader_version":"g2","results":[]`, "incompatible dataset or grader"},
		{"duplicate result", `{"case_id":"ticket","outcome":"pass"}`, `{"case_id":"ticket","outcome":"pass"},{"case_id":"ticket","outcome":"fail"}`, "duplicate results"},
		{"outcome", `"outcome":"pass"`, `"outcome":"maybe"`, "invalid outcome"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Read(strings.NewReader(strings.Replace(input, tt.from, tt.to, 1)))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}
