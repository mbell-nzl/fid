package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadProjectConfigIgnoresWithdrawnKeys(t *testing.T) {
	t.Parallel()
	const current = `config_version = 1

[project]
id = "opaque-project-identity"
issue_prefix = "FID"

[storage]
artifact_root = "artifacts"
`
	for _, test := range []struct{ name, legacy string }{
		{"omitted", ""},
		{"former defaults", "[executor_limits]\nmax_output_bytes = 10485760\nmax_excerpt_bytes = 16384\n[maintenance]\nabandoned_attempt_grace_seconds = 300\n"},
		{"former invalid ranges", "[executor_limits]\nmax_output_bytes = 0\nmax_excerpt_bytes = -1\n[maintenance]\nabandoned_attempt_grace_seconds = -300\n"},
		{"ignored types", "[executor_limits]\nmax_output_bytes = \"unused\"\nmax_excerpt_bytes = false\n[maintenance]\nabandoned_attempt_grace_seconds = [1, 2]\n"},
		{"partial keys", "[executor_limits]\nmax_excerpt_bytes = 900\n"},
		{"empty sections", "[executor_limits]\n[maintenance]\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), ConfigFileName)
			contents := current + test.legacy
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadProjectConfig(path)
			want := ProjectConfig{ProjectID: "opaque-project-identity", IssuePrefix: "FID", ArtifactRoot: "artifacts"}
			if err != nil || got != want {
				t.Fatalf("ReadProjectConfig() = %+v, %v; want %+v", got, err, want)
			}
			if after, err := os.ReadFile(path); err != nil || string(after) != contents {
				t.Fatalf("reading changed existing config: %q, %v", after, err)
			}
		})
	}
}
