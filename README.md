# Eval Diet

Eval Diet is a local Go CLI that selects a small AI evaluation suite from past runs. It explains which historical regressions the suite would have caught and which it would have missed.

## Run the fixture

```sh
go run ./cmd/eval-diet select --max-tests 2 testdata/small-history.json
go run ./cmd/eval-diet select --max-tests 1 --json testdata/small-history.json
go test ./...
```

With two slots, the CLI picks `duplicate_charge` (changes A and B) and `cannot_sign_in` (change C). The refund case also caught change A, which the first pick already covered. With one slot, change C is a known miss. The runner error on `late_delivery` in change B appears as an unknown comparison at either budget.

## Read the code in this order

1. [Fixture](testdata/small-history.json) contains five stable case IDs, an approved baseline, and three candidate runs. Reordering a run's result rows leaves the comparison unchanged.
2. [History reader](internal/history/history.go) validates IDs and versions and compares each candidate against an earlier baseline. A passing baseline case that fails on the candidate is a regression. Missing, skipped, and error outcomes are unknown.
3. [Selector](internal/selector/selector.go) reserves space for all `must_run` cases, then picks the case that catches the most additional changes. Case IDs break ties. The selector stops when the budget is full or no remaining test adds coverage.
4. [CLI](cmd/eval-diet/main.go) parses the command and prints the same result as text or JSON.

Try adding `"cancel_subscription"` to the fixture's `must_run` list and rerunning with a budget of one. The pinned case uses the only slot, so the report shows all three known misses.

The version 1 history format allows up to 16 MiB per file. Use one case list and keep the dataset and grader versions identical within each baseline comparison. The fixture uses synthetic results. Backtesting on later changes is the next milestone.
