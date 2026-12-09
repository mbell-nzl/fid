package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProjectIdentityIgnoresNonProjectKeys(t *testing.T) {
	t.Parallel()
	const id = "project-0123456789abcdef0123456789abcdef"
	for _, test := range []struct{ name, policy string }{
		{"unknown table", "[future]\nenabled = true\n"},
		{"unknown nested key", "[checks.test]\nrun = ['true']\ntimeout = '1m'\nfuture = true\n"},
		{"unknown root key", "future = true\n"},
		{"inline table", "future = { enabled = true }\n"},
		{"dotted key", "future.enabled = true\n"},
		{"array of tables", "[[future]]\nenabled = true\n"},
		{"wrong policy type", "[checks.test]\nrun = true\n"},
		{"invalid policy value", "[checks.test]\nrun = ['true']\ntimeout = 'forever'\n"},
		{"policy key spelling", "[lanes.assured]\nAUTO_MERGE = true\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			path := filepath.Join(root, ProjectIdentityFileName)
			contents := test.policy + "\n[project]\nid = '" + id + "'\n"
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := ReadProjectIdentity(root); err != nil || got != id {
				t.Fatalf("identity = %q, %v; want %q", got, err, id)
			}
			if err := EnsureProjectIdentity(root, id); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != contents {
				t.Fatalf("identity file = %q, %v; want unchanged %q", got, err, contents)
			}
			if _, err := DecodeProject([]byte(contents)); err == nil {
				t.Fatal("policy reader accepted invalid policy")
			}
		})
	}
}

func TestProjectIdentityStillValidatesProjectTable(t *testing.T) {
	t.Parallel()
	const id = "'project-0123456789abcdef0123456789abcdef'"
	for _, test := range []struct{ name, contents string }{
		{"missing project", "[future]\nenabled = true\n"},
		{"missing ID", "[project]\n"},
		{"invalid ID", "[project]\nid = '../other'\n"},
		{"wrong ID type", "[project]\nid = 1\n"},
		{"wrong table type", "project = 'invalid'\n"},
		{"unknown project key", "[project]\nid = " + id + "\nfuture = true\n"},
		{"unknown project table", "[project]\nid = " + id + "\n[project.future]\nenabled = true\n"},
		{"project spelling", "[PROJECT]\nid = " + id + "\n"},
		{"ID spelling", "[project]\nID = " + id + "\n"},
		{"case colliding ID", "[project]\nid = " + id + "\nID = " + id + "\n"},
		{"duplicate ID", "[project]\nid = " + id + "\nid = " + id + "\n"},
		{"malformed ignored table", "[project]\nid = " + id + "\n[future\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			path := filepath.Join(root, ProjectIdentityFileName)
			if err := os.WriteFile(path, []byte(test.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadProjectIdentity(root)
			var invalid *InvalidConfigError
			if got != "" || !errors.As(err, &invalid) || invalid.Path != path {
				t.Fatalf("identity = %q, %v; want invalid config at %s", got, err, path)
			}
		})
	}
}
