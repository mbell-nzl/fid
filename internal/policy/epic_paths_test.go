package policy

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestEpicProtectedPathsPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, raw string
		want      []string
		invalid   bool
	}{
		{"unset", "", nil, false},
		{"empty", "[epic]\nprotected_paths=[]", nil, false},
		{"canonical", "[epic]\nprotected_paths=['internal/epicrun/**','.fid.toml','.fid.toml']", []string{".fid.toml", "internal/epicrun/**"}, false},
		{"case alias", "[epic]\nProtected_Paths=['.fid.toml']", nil, true},
		{"invalid pattern", "[epic]\nprotected_paths=['../.fid.toml']", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file, err := config.DecodeProject([]byte(tc.raw))
			if tc.invalid {
				if err == nil {
					t.Fatal("accepted invalid protected paths")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			effective := Resolve(file)
			if !reflect.DeepEqual(effective.EpicProtectedPaths, tc.want) {
				t.Fatalf("protected paths = %v, want %v", effective.EpicProtectedPaths, tc.want)
			}
			if err := effective.ValidateRecorded(); err != nil {
				t.Fatal(err)
			}
			raw, err := effective.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"epic_protected_paths"`) != (len(tc.want) > 0) {
				t.Fatalf("policy snapshot = %s", raw)
			}
		})
	}
}

func TestEpicProtectedPathsRecordedPolicy(t *testing.T) {
	t.Parallel()
	file, err := config.DecodeProject([]byte("[epic]\nprotected_paths=['.fid.toml']"))
	if err != nil {
		t.Fatal(err)
	}
	effective := Resolve(file)
	effective.EpicProtectedPaths = []string{"../.fid.toml"}
	if err := effective.ValidateRecorded(); err == nil || !strings.Contains(err.Error(), "epic_protected_paths") {
		t.Fatalf("recorded protected-path refusal: %v", err)
	}
}
