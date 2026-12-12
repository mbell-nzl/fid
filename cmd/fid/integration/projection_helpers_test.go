//go:build integration

package integration

// Shared process/JSON/filesystem helpers have no kernel fixture dependency.
import (
	"archive/zip"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func p22FaultDB(t *testing.T, root string) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", filepath.Join(config.LedgerDir(root), config.DatabaseFileName))
	p22FaultOK(t, err)
	return conn
}

func p22FaultProjection(t *testing.T, root string) map[string][]string {
	t.Helper()
	conn := p22FaultDB(t, root)
	defer func() { _ = conn.Close() }()
	return p22FaultProjectionFromDB(t, conn)
}

func p22FaultProjectionFromDB(t *testing.T, conn *sql.DB) map[string][]string {
	t.Helper()
	if err := projectioncmp.ValidateLocal(conn, time.Unix(0, 1), integrationProjectionBuild(t), false); err != nil {
		t.Fatal(err)
	}
	snapshot, err := projectioncmp.Read(conn)
	p22FaultOK(t, err)
	return snapshot
}

func p22FaultOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func p22ArchiveEntries(t *testing.T, path string) map[string][]byte {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open archive %s: %v", path, err)
	}
	defer func() { _ = reader.Close() }()
	files := append([]*zip.File(nil), reader.File...)
	sort.Slice(files, func(left, right int) bool { return files[left].Name < files[right].Name })
	entries := make(map[string][]byte, len(files))
	for _, file := range files {
		input, err := file.Open()
		if err != nil {
			t.Fatalf("open archive entry %s: %v", file.Name, err)
		}
		data, readErr := io.ReadAll(input)
		closeErr := input.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("read archive entry %s: read=%v close=%v", file.Name, readErr, closeErr)
		}
		entries[file.Name] = data
	}
	return entries
}

func p23PortableAllRows(t *testing.T, conn *sql.DB) map[string][]string {
	t.Helper()
	return p22FaultProjectionFromDB(t, conn)
}

func p23PortableTreeDigest(t *testing.T, root string) string {
	t.Helper()
	hash := sha256.New()
	err := filepath.WalkDir(root, func(path string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if filepath.Base(path) == config.DatabaseFileName {
			snapshot, err := projectioncmp.ReadFile(path, integrationProjectionBuild(t))
			if err != nil {
				return err
			}
			data, err = json.Marshal(snapshot)
			if err != nil {
				return err
			}
		}
		_, _ = hash.Write([]byte(strings.TrimPrefix(path, root)))
		_, _ = hash.Write(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func p23PortableAssertRows(t *testing.T, phase string, before, after map[string][]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Errorf("%s table inventory changed: live=%d current=%d", phase, len(before), len(after))
	}
	for table := range before {
		if !reflect.DeepEqual(before[table], after[table]) {
			t.Errorf("%s %s rows changed: live=%v current=%v", phase, table, before[table], after[table])
		}
	}
}
