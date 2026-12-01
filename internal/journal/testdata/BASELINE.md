# Projections before the migration baseline

These are real, closed SQLite projections, copied on 2026-12-01 from
temporary repositories used by pinned older fid binaries. They are never
opened in place by a test. Both have a complete, matching journal checkpoint
and a clean replay status, so a missing checkpoint cannot hide a missing
cache version bump.

| Fixture | Binary source | Migration/cache | SHA-256 |
|---|---|---|---|
| `projection-44.sqlite` | `21dccc00244f451529eef0e63f56122ba1b5c127` | `44/25` | `62b54a3a5f69d58161749977d27cda91d67ac216e37be1830faa324a01befda4` |
| `projection-45.sqlite` | `d07f036f6e4a025163ca00ae504b32c5ea34e8e6` | `45/26` | `d33c0fa4c3f04370bba98af2042fb6f6b5f59c6e97600852c3329003d2de1f88` |

The first was made by importing `internal/backup/testdata/schema-44.zip`
with its pinned binary into an empty temporary Git repository:

```sh
fid-44 --json export import /absolute/path/to/schema-44.zip \
  --repository /absolute/temporary/project --idempotency-key fixture-import
```

The second was copied after creating and validating `schema-45.zip`, using
the recipe beside that archive. In each case, copy the closed
`.git/fid/fid.sqlite` into this directory. Go and module caches stay at the
caller's configured paths; `HOME`, `XDG_CONFIG_HOME` and `XDG_CACHE_HOME`
are isolated temporary directories. No backup target is used. New IDs and
timestamps change fixture digests when regenerating the schema-45 archive.

`TestPreBaselineProjectionRebuildsFromJournal` copies each database, restores
its archive's journal under the checkpoint's original filename, confirms
that checkpoint matches, and adds a projection-only sentinel table. The
next read must replace the projection, remove the sentinel and preserve
its domain rows. It must then match a fresh rebuild at `46/27`, and a
second read must need no rebuild. Schema 44 lacks migration 45's three epic
validation tables; their baseline rows must be empty.
