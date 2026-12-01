# Migration baseline golden

`migration45.golden.json` was captured on 2026-12-01 from the unmodified
migration chain at `d07f036f6e4a025163ca00ae504b32c5ea34e8e6`, using
`go1.26.2 linux/amd64` and the repository's SQLite driver. Its SHA-256 is
`cab9c6f3ff4a585d705411a45d9ba194fc9df07857c905e09aeb56e578fe7e76`.

It records every non-system schema object (tables, views, explicit indexes,
triggers), every table's seed rows including empty tables, and the normal
connection's foreign keys, recursive triggers, busy timeout, synchronous,
journal mode, auto vacuum, encoding, user version and application ID.
SQL whitespace is collapsed; other SQL text and all seed values are exact.
SQLite's migration bookkeeping table and its index are excluded because
only the migration version changes. Implicit indexes are represented by
their table constraints and separately checked by the workflow/FK tests.

To recapture it, extract that pinned commit to a temporary directory with
`git archive`, copy `capture-chain.go.txt` from this directory into its
`internal/db/capture_chain_test.go`, and run there:

```sh
FID_BASELINE_GOLDEN=/absolute/temporary/migration45.golden.json \
  go test -count=1 ./internal/db -run '^TestCaptureMigration45Golden$'
```

The capture helper uses the same snapshot format as the comparison test,
but builds its database with the old migration files. Do not regenerate the
golden from the new baseline. No fid executable or project ledger is opened.
