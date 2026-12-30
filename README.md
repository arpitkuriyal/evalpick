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

The version 1 history format allows up to 16 MiB per file. Use one case list and keep the dataset and grader versions identical within each baseline comparison.

## Replay historical changes

```sh
go run ./cmd/eval-diet backtest --max-tests 2,3 testdata/backtest-history.json
go run ./cmd/eval-diet backtest --max-tests 2,3 --json testdata/backtest-history.json
```

The [backtest fixture](testdata/backtest-history.json) pins `cancel_subscription`. At budget 3, Eval Diet flags change D through the duplicate-charge failure and still misses the critical refund failure. This is why the report counts both flagged changes and missed individual cases.

- **Decision time.** Set `started_at` to when the candidate's test suite would have been chosen. Set `available_at` to when a run's outcomes could first be used. Use RFC 3339 timestamps with a time zone. Every run needs `available_at`, every candidate needs `started_at`, and the approved baseline must be available before the candidate starts. Historical results with timestamps at or after the candidate's start are excluded.
- **Comparable history.** Replay uses prior candidates with the same dataset and grader versions. A candidate with no comparable prior results is reported as warmup and skipped. The case pool and must-run list are fixed inputs to the replay, so choose cases and must-run settings that would have been known at the time. The original `select` fixture still works without timestamps.
- **Equal budgets.** Each strategy includes the must-run cases. Eval Diet prioritizes historical coverage, previous failures prioritizes assertion failures from the latest available compatible candidate, and random sampling uses three fixed seeds. Eval Diet and previous failures use the same seed-1 shuffled case pool for any slots left over, so each strategy runs exactly the budgeted number of cases. If more than one candidate has the latest availability timestamp, the previous-failures strategy uses the last run in case-sensitive run ID order.
- **Reading the report.** The denominator counts scored changes with a confirmed regression. One caught case flags the change. Other regression cases can still be missed, and optional `case_metadata` labels them by category and severity. Missing labels appear as `unlabeled`. Unknown comparisons are listed separately, including when a selected test has an unknown result. Larger budgets show their added cases. Results are flagged as sparse below five scored regressing changes.

Start with [the replay loop](internal/backtest/backtest.go). It decides what history is eligible, builds all strategies before scoring the candidate, and records what every budget catches. The fixture is synthetic. Measure actual feedback time by running the smoke and full suites under comparable conditions.
