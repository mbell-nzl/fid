.PHONY: fmt-check lint test coverage build check-restore check-two-worktree check-policy-from-main check-leak-test check-approval-binding check-done-refusals check-loop-selftest check-interrupt-scenario check-concurrency check-check-slots

FMT_DIRS = cmd internal migrations loops .github/scripts

# Require a run and pass event for every named test, even if go test exits 0.
NAMED_TEST = python3 .github/scripts/named_test.py

# gofmt -l exits 0 even when it lists files, so any listed file fails the check.
fmt-check:
	@files="$$(gofmt -l $(FMT_DIRS))" || exit 1; \
	if [ -n "$$files" ]; then printf 'gofmt would reformat:\n%s\n' "$$files"; exit 1; fi; \
	echo "gofmt: $(FMT_DIRS) formatted"

# golangci-lint caches each result with the path of the worktree that first
# linted it. Once that worktree is removed, lint elsewhere can't read the
# file's nolint comment and reports the issue. A gitignored cache in each
# worktree goes with it.
lint: export GOLANGCI_LINT_CACHE = $(CURDIR)/.golangci-cache
lint:
	go mod tidy -diff
	golangci-lint run ./...
	golangci-lint run --build-tags integration ./cmd/fid/integration/...
	golangci-lint run .github/scripts/race_packages.go

# Decision G (task 0.7): the race detector runs only in packages whose non-test
# code starts goroutines, found from the source the same way CI finds them.
test:
	python3 .github/scripts/ci_tests.py test

# FID-ad060c V1: exercise Go's result cache across sessions and child input edits.
.PHONY: check-fresh-test-results
check-fresh-test-results:
	$(NAMED_TEST) --tags testfreshness ./internal/gittest TestFreshTestResults

# V2 (RESET.md), check:leak-test: human output names no kernel words or IDs.
# make test runs it too; this runs only the leak checks.
check-leak-test:
	go test -count=1 -run '^TestV2Human' ./cmd/fid

# V8 (RESET.md), check:restore: back up, wipe, restore and compare. make test
# runs it too; this runs only it.
check-restore:
	$(NAMED_TEST) ./cmd/fid TestV8BackupWipeRestoreYieldsIdenticalState

# V3 (RESET.md), check:two-worktree: worktrees sharing one ledger never hold
# the same task, and fid next respects dependencies. make test runs it too;
# this runs only it.
check-two-worktree:
	$(NAMED_TEST) ./cmd/fid TestV3TwoWorktreesNeverHoldTheSameTask

# V4 (RESET.md): a stopped builder's committed and uncommitted work resumes
# in its worktree using fid's output, including the reason or open question.
check-interrupt-scenario:
	$(NAMED_TEST) ./cmd/fid TestV4InterruptedTaskResumesInItsWorktreeFromFidAlone

# V7 (RESET.md), check:policy-from-main: working-tree, index and local-branch
# edits cannot change policy; only the caller refreshing origin/<default> can.
# make test runs it too; this runs only it.
check-policy-from-main:
	$(NAMED_TEST) ./cmd/fid TestV7WorkingTreeEditsToPolicyChangeNothingUntilMerged

coverage:
	go test -race -gcflags=modernc.org/...=-d=checkptr=0 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

build:
	go build -o /tmp/fid ./cmd/fid

# V9 (RESET.md): stub-process contract and session guards. make test
# runs these too, through the test-only Go package.
check-loop-selftest:
	$(NAMED_TEST) ./loops TestV9LoopSelftest

# V6 (RESET.md), check:approval-binding: a real-terminal approval survives a
# clean rebase, becomes stale on an edit, and is renewed by a new decision.
check-approval-binding:
	$(NAMED_TEST) ./cmd/fid TestV6ApprovalSurvivesCleanRebaseAndStalesOnEdit

# V5 (RESET.md), check:done-refusals: public journeys refuse missing receipts,
# open majors and stale approvals; only merged work with green CI completes.
# make test runs it too; this runs only it.
check-done-refusals:
	$(NAMED_TEST) ./cmd/fid TestV5DoneRefusesWithoutReceiptsAndAcceptsMergedGreenWork

# ADR-0015 V2: edits to applied history rebuild or refuse, with file warnings.
# Exact test names make a missing/renamed verifier fail this check.
.PHONY: check-journal-edits
check-journal-edits:
	$(NAMED_TEST) ./internal/journal TestJournalEditsRebuildAppliedHistory TestJournalEditsRefuseMalformedHistory TestJournalEditsTouchAndAppend TestJournalEditsMissingAndTruncated TestJournalEditsRacyTimestamp TestJournalEditsChangedStableStat TestJournalEditsValidationBuild TestJournalEditsBuildValidatesStatefulRules TestJournalEditsUnknownBuildValidatesOncePerProcess TestJournalEditsUnknownBuildRecordNotTrusted TestJournalEditsRecordsMatchReplayAndCatchUp TestJournalEditsCompletedFileIncludesAllBytes TestJournalEditsRecordsAdvanceAtomically TestJournalEditsStatRefreshDoesNotWriteDuringWriter
	$(NAMED_TEST) ./internal/journal TestJournalEditsLiveAppendRecords TestJournalEditsLiveRolloverRecordsAtomic TestJournalEditsCompletedFileGrowthRebuilds
	$(NAMED_TEST) ./cmd/fid TestJournalEditsCommandWarning TestJournalEditsExportRebuildsProjection TestJournalEditsBackupRebuildsProjection
	$(NAMED_TEST) ./internal/export TestJournalEditsExportImportRecords
	$(NAMED_TEST) ./internal/bootstrap TestInitComparesWholeProjection TestInitComparesFutureTableRowsByPrimaryKey
	$(NAMED_TEST) ./internal/projectioncmp TestSnapshotsPreserveSQLiteValues

# V11 (RESET.md): loop, person and orchestrator share the ledger concurrently.
# The runner uses -count=1: this integration test builds fid in a subprocess.
check-concurrency:
	$(NAMED_TEST) --tags integration ./cmd/fid/integration TestConcurrentLoopPersonAndOrchestrator

# Parallel worktrees: task checks share configurable ledger slots.
check-check-slots:
	$(NAMED_TEST) --tags integration ./cmd/fid/integration TestCheckSlotsAcrossWorktrees

# ADR-0015 V3: explicit journal verification reports every bad line and
# leaves the journal and installed projection untouched on failure.
.PHONY: check-journal-verify
check-journal-verify:
	$(NAMED_TEST) ./internal/journal TestJournalVerifyReplayRules TestJournalVerifyDropsRejectedEvents TestJournalVerifyExplainsFollowOnFailures TestJournalVerifyPreservesReplayWhitespaceAndEOF TestJournalVerifyReturnsSetupAndIOErrors
	$(NAMED_TEST) ./cmd/fid TestJournalVerifyReportsEveryInvalidLineWithoutWriting TestJournalVerifyCapsFindings TestJournalVerifyFindsEditWithRestoredStat TestMaintenanceCheckJSONMatchesContract TestMaintenanceCheckRefreshesProjectionWithoutChangingJournal TestMaintenanceCheckStartedTaskNeedsNoKernelWarnings

# ADR-0015 V1: trust applied history until stat detection or explicit verify.
.PHONY: check-fresh-reads
check-fresh-reads:
	$(NAMED_TEST) ./cmd/fid TestFreshReadsParseNoAppliedLine
