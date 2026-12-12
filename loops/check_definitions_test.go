package loops

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestMain(m *testing.M) {
	os.Exit(gittest.Main(m))
}

func TestFmtCheckCoversMigrations(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		source string
		fails  bool
	}{
		{"formatted", "package migrations\n\nfunc example() {}\n", false},
		{"unformatted", "package migrations\n\nfunc example( ) { }\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := checkDefinitionRepo(t)
			writeCheckFile(t, root, "migrations/migrations.go", test.source, 0o600)
			cmd := checkMakeCommand(t, root, "fmt-check")
			output, err := cmd.CombinedOutput()
			if (err != nil) != test.fails {
				t.Fatalf("fmt-check = %v, want failure %t; output:\n%s", err, test.fails, output)
			}
			if test.fails && !strings.Contains(string(output), "migrations/migrations.go") {
				t.Fatalf("fmt-check omitted the unformatted migration: %s", output)
			}
		})
	}
}

func TestLintCoversIntegrationTaggedCode(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		exitCode int
	}{
		{"clean", 0}, {"integration diagnostic", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := checkDefinitionRepo(t)
			// Tool stubs exercise make's selection and failure propagation without
			// running a full lint or modifying the real module.
			writeCheckFile(t, root, "bin/go", "#!/bin/sh\nexit 0\n", 0o700)
			writeCheckFile(t, root, "bin/golangci-lint", fmt.Sprintf(`#!/bin/sh
if [ "$*" = 'run --build-tags integration ./cmd/fid/integration/...' ]; then
  echo 'integration lint selected'
  exit %d
fi
`, test.exitCode), 0o700)
			cmd := checkMakeCommand(t, root, "lint")
			cmd.Env = append(cmd.Env, "PATH="+filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
			output, err := cmd.CombinedOutput()
			if !strings.Contains(string(output), "integration lint selected") {
				t.Fatalf("lint skipped integration-tagged code: %s", output)
			}
			if (err != nil) != (test.exitCode != 0) {
				t.Fatalf("lint = %v with integration exit %d; output:\n%s", err, test.exitCode, output)
			}
		})
	}
}

func checkDefinitionRepo(t *testing.T) string {
	t.Helper()
	root := gittest.NewWorkspace(t)
	raw, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	writeCheckFile(t, root, "Makefile", string(raw), 0o600)
	for _, dir := range []string{"cmd", "internal", "migrations", "loops", ".github/scripts"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func checkMakeCommand(t *testing.T, root, target string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("make", "--no-print-directory", target)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+t.TempDir())
	return cmd
}

func writeCheckFile(t *testing.T, root, name, contents string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}
