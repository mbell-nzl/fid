package journal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJournalVerifyReplayRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, reason string
		forge        func(Event) Event
		edit         func([]byte) []byte
	}{
		{name: "stored line budget", reason: "1 MiB line budget", edit: func(raw []byte) []byte {
			return append(raw, bytes.Repeat([]byte("\r"), journalLineBudget)...)
		}},
		{name: "JSON shape", reason: "actor is incomplete", edit: func(raw []byte) []byte {
			return bytes.Replace(raw, []byte(`"producer":"fid-standalone"`), []byte(`"producer":""`), 1)
		}},
		{name: "ambiguous JSON before canonicalization", reason: "duplicate key", edit: func(raw []byte) []byte {
			return bytes.Replace(raw, []byte(`"event_schema":2`), []byte(`"event_schema":2,"event_schema":2`), 1)
		}},
		{name: "admission", reason: "lowercase", forge: func(e Event) Event {
			e.Effects[0].Table = "ISSUES"
			return e
		}},
		{name: "repeated Event ID", reason: "repeats Event ID", forge: func(e Event) Event {
			e.EventID = admissionPrefix()[1].EventID
			e.Effects[2].Values["journal_event_id"] = e.EventID
			return e
		}},
		{name: "dated ID order", reason: "out of order", forge: func(e Event) Event {
			e.EventID = "EVT-20261110-000005"
			e.Effects[2].Values["journal_event_id"] = e.EventID
			return e
		}},
		{name: "aggregate gap", reason: "sequence 3, want 2", forge: func(e Event) Event {
			e.Aggregate.Sequence = 3
			return e
		}},
		{name: "stateful admission", reason: "precondition conflict", forge: func(e Event) Event {
			e.Effects[0].Preconditions["updated_at"] = admissionStamp(99)
			return e
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "replay")
			if err := os.WriteFile(w.file, w.journalWith(t, admissionLaneRaise()), 0600); err != nil {
				t.Fatal(err)
			}
			if findings, err := ValidateJournal(w.journal, testProjectMigrationsFS(t)); err != nil || len(findings) != 0 {
				t.Fatalf("valid control = %v, %v", findings, err)
			}
			event := admissionLaneRaise()
			if tc.forge != nil {
				event = tc.forge(event)
			}
			raw, err := MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			if tc.edit != nil {
				raw = tc.edit(raw)
			}
			if err := os.WriteFile(w.file, append(append(bytes.Clone(w.prefix), raw...), '\n'), 0600); err != nil {
				t.Fatal(err)
			}
			findings, err := ValidateJournal(w.journal, testProjectMigrationsFS(t))
			if err != nil || len(findings) != 1 {
				t.Fatalf("validation = %v, %v; want one finding", findings, err)
			}
			finding := findings[0]
			if finding.File != filepath.ToSlash(w.file) || finding.Line != 4 || !strings.Contains(finding.Err.Error(), tc.reason) {
				t.Fatalf("finding = %v, want line 4 naming %q", finding, tc.reason)
			}
			// Replay and verify use the same rule and message.
			var corrupt *CorruptJournalError
			replayErr := w.replayStored(t, "replay")
			var conflict *PreconditionConflictError
			if errors.As(replayErr, &corrupt) {
				if corrupt.Err.Error() != finding.Err.Error() {
					t.Fatalf("verify rule %q differs from replay rule %q", finding.Err, corrupt.Err)
				}
			} else if !errors.As(replayErr, &conflict) || !strings.Contains(finding.Err.Error(), conflict.Error()) {
				t.Fatalf("replay = %v; verify = %v", replayErr, finding)
			}
		})
	}
}

func TestJournalVerifyDropsRejectedEvents(t *testing.T) {
	t.Parallel()
	for _, rule := range []string{"shape", "aggregate", "stateful"} {
		t.Run(rule, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "replay")
			bad := admissionLaneRaise()
			switch rule {
			case "shape":
				bad.Effects[0].Table = "ISSUES"
			case "aggregate":
				bad.Aggregate.Sequence = 3
			case "stateful":
				// This guard is well-shaped but stale. The first Effect has
				// already changed updated_at when the second one refuses.
				bad.Effects[1].Prior["revision"] = 99
				bad.Effects[1].Preconditions["revision"] = 99
				bad.Effects[1].Values["revision"] = 100
			}
			// Retry the corrected Event with the same identity. A rejected line
			// must consume neither its Event ID, dated ID nor aggregate sequence.
			writeReplayEvents(t, w.file, append(append(admissionPrefix(), bad), admissionLaneRaise())...)
			findings, err := ValidateJournal(w.journal, testProjectMigrationsFS(t))
			if err != nil || len(findings) != 1 || findings[0].Line != 4 {
				t.Fatalf("corrected retry after %s failure = %v, %v", rule, findings, err)
			}
			if rule == "stateful" && !strings.Contains(findings[0].Err.Error(), "precondition conflict") {
				t.Fatalf("stateful rejection = %v, want a precondition conflict after an earlier Effect", findings[0])
			}
		})
	}
}

func TestJournalVerifyExplainsFollowOnFailures(t *testing.T) {
	t.Parallel()
	w := newAdmissionWorkspace(t, admissionPrefix(), "replay")
	bad := admissionLaneRaise()
	bad.Effects[0].Table = "ISSUES"
	follow := admissionLaneRaise()
	// Undated identities isolate the aggregate gap from dated ID order.
	bad.EventID, follow.EventID = "EVT-bad", "EVT-follow"
	bad.Effects[2].Values["journal_event_id"] = bad.EventID
	follow.Effects[2].Values["journal_event_id"] = follow.EventID
	follow.Aggregate.Sequence = 3
	writeReplayEvents(t, w.file, append(admissionPrefix(), bad, follow)...)
	findings, err := ValidateJournal(w.journal, testProjectMigrationsFS(t))
	if err != nil || len(findings) != 2 {
		t.Fatalf("validation = %v, %v", findings, err)
	}
	if findings[1].Line != 5 || !strings.Contains(findings[1].Err.Error(), "sequence 3, want 2") || !strings.Contains(findings[1].Err.Error(), "after an earlier failure") {
		t.Fatalf("follow-on finding = %v", findings[1])
	}
}

func TestJournalVerifyPreservesReplayWhitespaceAndEOF(t *testing.T) {
	t.Parallel()
	w := newAdmissionWorkspace(t, admissionPrefix(), "replay")
	raw := w.journalWith(t, admissionLaneRaise())
	// Replay accepts blank lines, padding, CRLF and a final unterminated
	// line. Verification must use those same rules and physical line numbers.
	raw = bytes.ReplaceAll(raw, []byte("\n"), []byte(" \r\n\n"))
	raw = bytes.TrimSuffix(raw, []byte("\r\n\n"))
	if err := os.WriteFile(w.file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	findings, err := ValidateJournal(w.journal, testProjectMigrationsFS(t))
	if err != nil || len(findings) != 0 {
		t.Fatalf("valid padded journal = %v, %v", findings, err)
	}
	if err := w.replayStored(t, "replay"); err != nil {
		t.Fatalf("replay refused padded control: %v", err)
	}
	if err := os.WriteFile(w.file, append(raw, []byte("\n\n{broken}")...), 0600); err != nil {
		t.Fatal(err)
	}
	findings, err = ValidateJournal(w.journal, testProjectMigrationsFS(t))
	if err != nil || len(findings) != 1 || findings[0].Line != 9 {
		t.Fatalf("unterminated bad line = %v, %v; want physical line 9", findings, err)
	}
}

func TestJournalVerifyReturnsSetupAndIOErrors(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing directory", "unreadable file", "missing migrations"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "replay")
			dir := w.journal
			migrations := testProjectMigrationsFS(t)
			switch mode {
			case "missing directory":
				dir = filepath.Join(dir, "absent")
			case "unreadable file":
				if err := os.Remove(w.file); err != nil {
					t.Fatal(err)
				}
				// A broken symlink gives a deterministic open failure, even as root.
				if err := os.Symlink(filepath.Join(dir, "absent"), w.file); err != nil {
					t.Fatal(err)
				}
			case "missing migrations":
				migrations = nil
			}
			findings, err := ValidateJournal(dir, migrations)
			if err == nil || len(findings) != 0 {
				t.Fatalf("validation = %v, %v; want setup/IO error", findings, err)
			}
		})
	}
}
