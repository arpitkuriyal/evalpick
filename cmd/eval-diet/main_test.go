package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arpitkuriyal/evalpick/internal/selector"
)

func TestSelectFixture(t *testing.T) {
	// Use the README fixture so tests check what a first-time user will see.
	fixture := filepath.Join("..", "..", "testdata", "small-history.json")
	var out bytes.Buffer
	if err := run([]string{"select", "--max-tests", "2", fixture}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"duplicate_charge (historical coverage) catches change-a, change-b",
		"cannot_sign_in (historical coverage) catches change-c",
		"3 of 3 confirmed regressing changes",
		"Unknown results for change-b (cases: late_delivery)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report missing %q:\n%s", want, out.String())
		}
	}

	// Lower the budget to force a known miss and check the machine-readable output.
	out.Reset()
	if err := run([]string{"select", "--max-tests", "1", "--json", fixture}, &out); err != nil {
		t.Fatal(err)
	}
	var report selector.Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.CaughtChanges != 2 || len(report.Missed) != 1 || report.Missed[0].ChangeID != "change-c" {
		t.Fatalf("unexpected report: %+v", report)
	}
}
