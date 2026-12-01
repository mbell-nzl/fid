package backup

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/export"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestMemberChecksPrecedeArchiveConstruction(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ name, code string }{
		{"missing", "entry-missing"}, {"extra", "entry-extra"},
		{"changed", CheckMemberDigest}, {"resized", "size-mismatch"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			members := historicalMembers(t)
			var header folderHeader
			if err := json.Unmarshal(members["manifest.json"], &header); err != nil {
				t.Fatal(err)
			}
			name := "journal/00000001.jsonl"
			switch row.name {
			case "missing":
				delete(members, name)
			case "extra":
				name = "extra.txt"
				members[name] = []byte("extra")
			case "changed":
				members[name] = []byte(strings.Replace(string(members[name]), "Written", "Changed", 1))
			case "resized":
				members[name] = append(members[name], 'x')
			}
			repository, tree := memberFolder(t, header.ProjectID, members)
			payload, err := json.Marshal(manifest{Schema: ManifestSchema, ProjectID: header.ProjectID})
			if err != nil {
				t.Fatal(err)
			}
			scratch := t.TempDir()
			_, err = folderArchive(repository, tree, header.ProjectID, ManifestSchema, payload, scratch)
			var invalid *export.InvalidArchiveError
			if !errors.As(err, &invalid) || len(invalid.Checks) != 1 || invalid.Checks[0].Code != row.code || !strings.Contains(invalid.Checks[0].Detail, name) {
				t.Fatalf("member check = %v, want %s naming %s", err, row.code, name)
			}
			if _, err := os.Stat(filepath.Join(scratch, ArchiveName)); !os.IsNotExist(err) {
				t.Fatalf("archive created before member verification: %v", err)
			}
		})
	}
}

func historicalMembers(t *testing.T) map[string][]byte {
	t.Helper()
	reader, err := zip.OpenReader("testdata/schema-44.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	members := map[string][]byte{}
	for _, file := range reader.File {
		input, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		members[file.Name], err = io.ReadAll(input)
		if closeErr := input.Close(); err != nil || closeErr != nil {
			t.Fatalf("read fixture member: %v, %v", err, closeErr)
		}
	}
	return members
}

func memberFolder(t *testing.T, id string, members map[string][]byte) (clone, string) {
	t.Helper()
	root := gittest.NewWorkspace(t)
	repository := clone{gitDir: filepath.Join(root, ".git"), workingDir: root,
		environment: gitEnvironment(append(os.Environ(), "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir()))}
	tree := &memberTree{}
	for name, contents := range members {
		blob, err := repository.output(strings.NewReader(string(contents)), "hash-object", "-w", "--stdin")
		if err != nil {
			t.Fatal(err)
		}
		tree.add(id+"/"+name, blob)
	}
	oid, err := tree.write(repository)
	if err != nil {
		t.Fatal(err)
	}
	return repository, oid
}
