package journal

import (
	"archive/zip"
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

// Use the real older writer's prefix, without reading its 50 MiB body.
func historicalCheckArtifact(t *testing.T) ([]Event, Event) {
	t.Helper()
	archive, err := zip.OpenReader(filepath.Join("..", "backup", "testdata", "schema-44-large-artifact.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	var prefix []Event
	for _, member := range archive.File {
		if !strings.HasPrefix(member.Name, "journal/") {
			continue
		}
		input, err := member.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = input.Close() }()
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			var event Event
			if err := event.UnmarshalJSON(scanner.Bytes()); err != nil {
				t.Fatal(err)
			}
			if event.EventType == "check.artifact-kept" {
				return prefix, event
			}
			prefix = append(prefix, event)
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("historical fixture has no kept Artifact")
	return nil, Event{}
}

func TestArtifactAdmissionHistoricalCeilingAcrossJournalPaths(t *testing.T) {
	t.Parallel()
	for _, size := range []int64{(50 << 20) + 1, 64 << 20, (64 << 20) + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			t.Parallel()
			prefix, event := historicalCheckArtifact(t)
			event.Effects[0].Values["size_bytes"] = size
			for _, mode := range admissionModes(event) {
				t.Run(mode, func(t *testing.T) {
					w := historicalArtifactWorkspace(t, prefix, mode)
					err := w.admit(t, mode, event)
					if size <= 64<<20 {
						if err != nil {
							t.Fatalf("historical Artifact refused: %v", err)
						}
					} else if err == nil || !strings.Contains(err.Error(), "Artifact exceeds") {
						t.Fatalf("oversized Artifact admission = %v", err)
					}
				})
			}
		})
	}
}

func TestArtifactAdmissionCeilingForSharedAndRestoredFiles(t *testing.T) {
	t.Parallel()
	for _, size := range []int64{64 << 20, (64 << 20) + 1} {
		for _, availability := range []string{"available", "missing"} {
			t.Run(fmt.Sprintf("%d/%s", size, availability), func(t *testing.T) {
				t.Parallel()
				prefix, event := historicalCheckArtifact(t)
				w := historicalArtifactWorkspace(t, prefix, "project")
				conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
				defer closeProjectDB(t, conn)
				artifact := event.Effects[0]
				// Model an already recorded Artifact, shared by a later check.
				_, err := conn.Exec(`INSERT INTO referenced_artifacts (id,digest,media_type,size_bytes,retention_class,availability,location_policy,created_at,expires_at) VALUES (?,?,'application/octet-stream',?,'evidence',?,'content-addressed',?,NULL)`, artifact.PK["id"], artifact.Values["digest"], size, availability, artifact.Values["created_at"])
				if err != nil {
					t.Fatal(err)
				}
				if availability == "available" {
					event.Effects = event.Effects[1:]
				} else {
					event.Effects[0] = Effect{Op: "update", Table: "referenced_artifacts", PK: artifact.PK, Values: map[string]any{"availability": "available"}, Preconditions: map[string]any{"availability": availability}, Prior: map[string]any{"availability": availability}}
				}
				err = w.admit(t, "project", event)
				if size <= 64<<20 {
					if err != nil {
						t.Fatalf("historical shared Artifact refused: %v", err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "Artifact exceeds") {
					t.Fatalf("oversized shared Artifact admission = %v", err)
				}
			})
		}
	}
}

func historicalArtifactWorkspace(t *testing.T, prefix []Event, mode string) admissionWorkspace {
	t.Helper()
	w := newAdmissionWorkspace(t, prefix, mode)
	// Keep the real writer's dates. The shared helper initially uses a fixed
	// filename; live append must see the prefix under its actual date.
	file := filepath.Join(w.journal, prefix[0].OccurredAt.UTC().Format("2006-01-02")+".jsonl")
	if err := os.Rename(w.file, file); err != nil {
		t.Fatal(err)
	}
	w.file = file
	return w
}
