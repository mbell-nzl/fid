package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStatusAndShowKeepPathsWithSpacesWhole(t *testing.T) {
	t.Parallel()
	f := newStatusFixtureAt(t, 100*time.Hour, "", "work tree")
	f.configHome = filepath.Join(f.configHome, "user config")
	f.writeUserConfig("invalid TOML [")
	nextWork(f)
	f.hold("HLD-aaaaaa", "FID-71a0c2", "", 2*time.Hour)
	for _, tc := range []struct {
		name string
		args []string
		path string
	}{
		{"backup config", []string{"status"}, filepath.Join(f.configHome, "fid", "config.toml")},
		{"working directory", []string{"show", "FID-71a0c2"}, f.workspace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := f.run(tc.args...)
			if got.err != nil || got.stderr != "" {
				t.Fatalf("%v = %#v", tc.args, got)
			}
			if !strings.Contains(got.stdout, tc.path) {
				t.Fatalf("path %q was split in human output:\n%s", tc.path, got.stdout)
			}
		})
	}
}
