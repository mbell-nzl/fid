package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestJournalVerifyReportsEveryInvalidLineWithoutWriting(t *testing.T) {
	t.Parallel()
	for _, missingDB := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing projection %t", missingDB), func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), "workspace\tname")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			clonePristineWorkspaceInto(t, root)
			paths := config.WorkspacePathsForRoot(root)
			if missingDB {
				if err := os.Remove(paths.DatabasePath); err != nil {
					t.Fatal(err)
				}
			} else {
				conn, err := fiddb.Open(paths.DatabasePath)
				if err != nil {
					t.Fatal(err)
				}
				seedCorruptWorkflowFixture(t, conn, "FID-invalid-workflow")
				closeCommandDB(t, conn)
			}
			// A valid pending Event must not reach the installed projection when
			// any later line is invalid.
			appendCommandIssueEvent(t, root, journal.Event{
				EventSchema: journal.EventSchemaV1, EventType: "label.seeded", Actor: journal.Actor{Role: "tl"},
				Command: journal.Command{Argv: []string{"fid", "maintenance", "seed"}, CWD: ".", FIDVersion: "test"},
				Effects: []journal.Effect{{Op: "insert", Table: "labels", PK: map[string]any{"name": "verify-pending"}, Values: map[string]any{"description": "pending"}}},
			})
			// Independent failures in separate files, after the valid history.
			first := filepath.Join(paths.JournalDir, "2099-01-01.jsonl")
			second := filepath.Join(paths.JournalDir, "2099-01-02.jsonl")
			for _, path := range []string{first, second} {
				if err := os.WriteFile(path, []byte("\n{broken}\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := journalVerifyDigests(t, config.LedgerDir(root))
			response := journalVerifyFailure(t, root)
			findings := response["errors"].([]any)
			if len(findings) != 2 {
				t.Fatalf("findings = %#v, want two journal findings and no structural findings", findings)
			}
			for i, path := range []string{first, second} {
				finding := findings[i].(map[string]any)
				if finding["check"] != "journal" || finding["entity_id"] != filepath.ToSlash(gittest.ResolvedPath(t, path))+":2" || !strings.Contains(finding["message"].(string), "invalid character") {
					t.Fatalf("finding = %#v, want journal failure at %s:2", finding, path)
				}
			}
			warnings := response["warnings"].([]any)
			if len(warnings) != 1 || !strings.Contains(warnings[0].(map[string]any)["message"].(string), "projection checks were skipped") {
				t.Fatalf("warnings = %#v, want skipped projection warning", warnings)
			}
			assertHumanJournalVerifyFailure(t, root, response)
			if !reflect.DeepEqual(before, journalVerifyDigests(t, config.LedgerDir(root))) {
				t.Fatal("invalid journal validation changed ledger files or projection digests")
			}
		})
	}
}

func TestJournalVerifyCapsFindings(t *testing.T) {
	t.Parallel()
	for _, count := range []int{99, 100, 101, 1100} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			t.Parallel()
			root := clonePristineWorkspace(t)
			path := filepath.Join(config.WorkspacePathsForRoot(root).JournalDir, "2099-01-01.jsonl")
			if err := os.WriteFile(path, bytes.Repeat([]byte("{broken}\n"), count), 0600); err != nil {
				t.Fatal(err)
			}
			response := journalVerifyFailure(t, root)
			findings := response["errors"].([]any)
			if len(findings) != min(count, 100) {
				t.Fatalf("got %d findings, want %d", len(findings), min(count, 100))
			}
			last := findings[len(findings)-1].(map[string]any)
			stopped := strings.Contains(last["message"].(string), "validation stopped at 100")
			if stopped != (count >= 100) || last["entity_id"] != fmt.Sprintf("%s:%d", filepath.ToSlash(gittest.ResolvedPath(t, path)), min(count, 100)) {
				t.Fatalf("last finding = %#v", last)
			}
			human := assertHumanJournalVerifyFailure(t, root, response)
			if strings.Count(human, filepath.ToSlash(gittest.ResolvedPath(t, path))+":") != min(count, 100) {
				t.Fatalf("human output does not contain exactly %d journal locations: %s", min(count, 100), human)
			}
			if strings.Contains(human, "validation stopped at 100") != stopped {
				t.Fatalf("human stop notice differs from JSON: %s", human)
			}
		})
	}
}

func TestJournalVerifyFindsEditWithRestoredStat(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	dir := config.WorkspacePathsForRoot(root).JournalDir
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("journal files: %v, %v", files, err)
	}
	path := files[0]
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Clone(raw)
	edited[0] = '!'
	if err := os.WriteFile(path, edited, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		t.Fatalf("stat not restored: %v", err)
	}
	before := journalVerifyDigests(t, config.LedgerDir(root))
	response := journalVerifyFailure(t, root)
	first := response["errors"].([]any)[0].(map[string]any)
	if first["entity_id"] != filepath.ToSlash(gittest.ResolvedPath(t, path))+":1" {
		t.Fatalf("finding = %#v, want edited first line", first)
	}
	if !reflect.DeepEqual(before, journalVerifyDigests(t, config.LedgerDir(root))) {
		t.Fatal("verification changed the ledger")
	}
}

func assertHumanJournalVerifyFailure(t *testing.T, root string, response map[string]any) string {
	t.Helper()
	got := executeCommandForTest(root, "maintenance", "check")
	if got.err == nil || got.stdout != "" {
		t.Fatalf("human check = %+v, want stderr-only failure", got)
	}
	if !strings.HasPrefix(got.stderr, houseFailureText("error: maintenance check found integrity divergence\nreason: projection-divergence; status=fail\n")) {
		t.Fatalf("human failure lost its summary: %s", got.stderr)
	}
	if strings.ContainsAny(got.stderr, "\t\r\x1b") {
		t.Fatalf("human findings contain unescaped control characters: %q", got.stderr)
	}
	for _, collection := range []string{"errors", "warnings"} {
		severity := "✗ error:"
		if collection == "warnings" {
			severity = "⚠"
		}
		for _, raw := range response[collection].([]any) {
			finding := raw.(map[string]any)
			want := fmt.Sprintf("%s journal · %s: %s", severity, cli.EscapeControlText(finding["entity_id"].(string)), cli.EscapeControlText(finding["message"].(string)))
			if !strings.Contains(strings.Join(strings.Fields(got.stderr), " "), strings.Join(strings.Fields(want), " ")) {
				t.Fatalf("human output omits %s finding %q: %s", collection, want, got.stderr)
			}
		}
	}
	return got.stderr
}

func journalVerifyFailure(t *testing.T, root string) map[string]any {
	t.Helper()
	got := executeCommandForTest(root, "--json", "maintenance", "check")
	if got.err == nil || got.stdout != "" {
		t.Fatalf("check = %+v, want stderr-only failure", got)
	}
	envelope := decodeMaintenanceEnvelope(t, got.stderr)
	failure := envelope["error"].(map[string]any)
	if failure["code"] != "projection-divergence" {
		t.Fatalf("failure = %#v, want projection-divergence findings", failure)
	}
	result := failure["details"].(map[string]any)
	if result["status"] != "fail" {
		t.Fatalf("status = %v, want fail", result["status"])
	}
	return result
}

func journalVerifyDigests(t *testing.T, dir string) map[string][sha256.Size]byte {
	t.Helper()
	result := make(map[string][sha256.Size]byte)
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err == nil {
			result[path] = sha256.Sum256(raw)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
