package config

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/mbell-nzl/fid/internal/pathglob"
)

// ProjectFile is the complete .fid.toml schema used for policy reads.
// Policy consumers allow ProjectID to be absent.
type ProjectFile struct {
	ProjectID            string
	Checks               map[string]Check
	Lanes                map[string]Lane
	TestAdequacy         []string
	TestAdequacySet      bool
	Orchestrators        []string
	RequiredGitHubChecks []string
	EpicProtectedPaths   []string
	MaxBehindUpdates     int64
}

type Check struct {
	Run         []string      `json:"run"`
	Timeout     time.Duration `json:"timeout_ns"`
	DefinedBy   []string      `json:"defined_by"`
	WhenChanged []string      `json:"when_changed"`
	Artifacts   []string      `json:"artifacts,omitempty"`
}

type Lane struct {
	Paths       []string `json:"paths"`
	Checks      []string `json:"checks"`
	ChecksSet   bool     `json:"checks_set"`
	ReworkCap   int64    `json:"rework_cap"`
	TokenBudget int64    `json:"token_budget"`
	AutoMerge   bool     `json:"auto_merge"`
	// Nil retains the historical default and canonical encoding of snapshots.
	SeparateReview *bool `json:"separate_review,omitempty"`
}

// SeparateReviewRequired applies to the Assured lane only.
func (lane Lane) SeparateReviewRequired() bool {
	return lane.SeparateReview == nil || *lane.SeparateReview
}

type projectDocument struct {
	Epic struct {
		ProtectedPaths []string `toml:"protected_paths"`
	} `toml:"epic"`
	Merge struct {
		RequiredGitHubChecks []string `toml:"required_github_checks"`
		MaxBehindUpdates     *int64   `toml:"max_behind_updates"`
	} `toml:"merge"`
	Actors struct {
		Orchestrators []string `toml:"orchestrators"`
	} `toml:"actors"`
	Project struct {
		ID string `toml:"id"`
	} `toml:"project"`
	Checks map[string]struct {
		Run         []string `toml:"run"`
		Timeout     string   `toml:"timeout"`
		DefinedBy   []string `toml:"defined_by"`
		WhenChanged []string `toml:"when_changed"`
		Artifacts   []string `toml:"artifacts"`
	} `toml:"checks"`
	Lanes map[string]struct {
		Paths          []string `toml:"paths"`
		Checks         []string `toml:"checks"`
		ReworkCap      *int64   `toml:"rework_cap"`
		TokenBudget    int64    `toml:"token_budget"`
		AutoMerge      bool     `toml:"auto_merge"`
		SeparateReview *bool    `toml:"separate_review"`
	} `toml:"lanes"`
	Review struct {
		TestAdequacy []string `toml:"test_adequacy"`
	} `toml:"review"`
}

// DecodeProject refuses unknown keys and validates the complete policy file.
// Identity consumers use ReadProjectIdentity instead.
func DecodeProject(data []byte) (ProjectFile, error) {
	var document projectDocument
	metadata, err := toml.Decode(string(data), &document)
	if err != nil {
		return ProjectFile{}, fmt.Errorf("parse .fid.toml: %w", err)
	}
	if unknown := metadata.Undecoded(); len(unknown) != 0 {
		return ProjectFile{}, fmt.Errorf("parse .fid.toml: unknown key %s", unknown[0])
	}
	// Struct decoding is case-insensitive, but TOML keys and IsDefined are
	// case-sensitive. Check every original key, including inline/dotted keys,
	// before using decoded values or presence checks.
	for _, key := range metadata.Keys() {
		if !projectKeyKnown(key) {
			return ProjectFile{}, fmt.Errorf("parse .fid.toml: unknown key %s", key)
		}
	}
	if metadata.IsDefined("project") && !validBackupProjectID(document.Project.ID) {
		return ProjectFile{}, fmt.Errorf("project.id must be project- followed by 32 lowercase hexadecimal digits")
	}
	result := ProjectFile{ProjectID: document.Project.ID, Checks: map[string]Check{}, Lanes: map[string]Lane{}, TestAdequacy: document.Review.TestAdequacy, TestAdequacySet: metadata.IsDefined("review", "test_adequacy")}
	result.Orchestrators = document.Actors.Orchestrators
	result.RequiredGitHubChecks = document.Merge.RequiredGitHubChecks
	result.EpicProtectedPaths = document.Epic.ProtectedPaths
	if err := validateGlobs("epic.protected_paths", result.EpicProtectedPaths); err != nil {
		return ProjectFile{}, err
	}
	result.MaxBehindUpdates = 3
	if document.Merge.MaxBehindUpdates != nil {
		result.MaxBehindUpdates = *document.Merge.MaxBehindUpdates
		if result.MaxBehindUpdates < 1 {
			return ProjectFile{}, fmt.Errorf("merge.max_behind_updates must be a positive integer")
		}
	}
	if err := ValidateRequiredGitHubChecks(result.RequiredGitHubChecks); err != nil {
		return ProjectFile{}, err
	}
	if err := ValidateOrchestrators(result.Orchestrators); err != nil {
		return ProjectFile{}, err
	}
	if err := decodeChecks(document, &result); err != nil {
		return ProjectFile{}, err
	}
	if err := decodeLanes(document, metadata, &result); err != nil {
		return ProjectFile{}, err
	}
	if err := validateGlobs("review.test_adequacy", result.TestAdequacy); err != nil {
		return ProjectFile{}, err
	}
	return result, nil
}

func projectKeyKnown(key toml.Key) bool {
	switch key[0] {
	case "epic":
		return len(key) == 1 || len(key) == 2 && key[1] == "protected_paths"
	case "merge":
		return len(key) == 1 || len(key) == 2 && (key[1] == "required_github_checks" || key[1] == "max_behind_updates")
	case "actors":
		return len(key) == 1 || len(key) == 2 && key[1] == "orchestrators"
	case "project":
		return len(key) == 1 || len(key) == 2 && key[1] == "id"
	case "checks":
		if len(key) <= 2 { // Check names are project-defined and case-sensitive.
			return true
		}
		if len(key) == 3 {
			switch key[2] {
			case "run", "timeout", "defined_by", "when_changed", "artifacts":
				return true
			}
		}
	case "lanes":
		if len(key) == 1 {
			return true
		}
		if key[1] != "routine" && key[1] != "standard" && key[1] != "assured" {
			return false
		}
		if len(key) == 2 {
			return true
		}
		if len(key) == 3 {
			switch key[2] {
			case "paths", "checks", "rework_cap", "token_budget", "auto_merge", "separate_review":
				return true
			}
		}
	case "review":
		return len(key) == 1 || len(key) == 2 && key[1] == "test_adequacy"
	}
	return false
}

var orchestratorPattern = regexp.MustCompile(`^agent:[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidateRequiredGitHubChecks also checks names in historical policy snapshots.
// GitHub check names are exact, case-sensitive strings, not local check IDs.
func ValidateRequiredGitHubChecks(names []string) error {
	for _, name := range names {
		if strings.TrimSpace(name) == "" || strings.ContainsFunc(name, unicode.IsControl) {
			return fmt.Errorf("merge.required_github_checks requires nonblank names without control characters")
		}
	}
	return nil
}

// ValidateOrchestrators also validates actor lists in historical policy snapshots.
func ValidateOrchestrators(actors []string) error {
	for _, actor := range actors {
		if !orchestratorPattern.MatchString(actor) {
			return fmt.Errorf("actors.orchestrators requires well-formed agent: actors, got %q", actor)
		}
	}
	return nil
}

func decodeChecks(document projectDocument, result *ProjectFile) error {
	for name, check := range document.Checks {
		if len(check.Run) == 0 || check.Run[0] == "" {
			return fmt.Errorf("checks.%s.run must be non-empty argv with an executable", name)
		}
		timeout, err := time.ParseDuration(check.Timeout)
		if err != nil || timeout <= 0 {
			return fmt.Errorf("checks.%s.timeout must be a positive Go duration", name)
		}
		for field, globs := range map[string][]string{"defined_by": check.DefinedBy, "when_changed": check.WhenChanged} {
			if err := validateGlobs("checks."+name+"."+field, globs); err != nil {
				return err
			}
		}
		result.Checks[name] = Check{Run: check.Run, Timeout: timeout, DefinedBy: check.DefinedBy, WhenChanged: check.WhenChanged, Artifacts: check.Artifacts}
	}
	return nil
}

func decodeLanes(document projectDocument, metadata toml.MetaData, result *ProjectFile) error {
	for _, name := range []string{"routine", "standard", "assured"} {
		result.Lanes[name] = Lane{ReworkCap: 3}
	}
	for name, lane := range document.Lanes {
		if _, found := result.Lanes[name]; !found {
			return fmt.Errorf("unknown lane %q", name)
		}
		if name == "standard" && metadata.IsDefined("lanes", name, "paths") {
			return fmt.Errorf("lanes.standard.paths is refused: other paths are Standard")
		}
		if name == "assured" && metadata.IsDefined("lanes", name, "auto_merge") {
			return fmt.Errorf("lanes.assured.auto_merge is refused: a person always merges Assured work")
		}
		if name != "assured" && metadata.IsDefined("lanes", name, "separate_review") {
			return fmt.Errorf("lanes.%s.separate_review is refused: only Assured has a separate review", name)
		}
		cap := int64(3)
		if lane.ReworkCap != nil {
			cap = *lane.ReworkCap
		}
		if cap < 0 || lane.TokenBudget < 0 {
			return fmt.Errorf("lanes.%s.rework_cap and token_budget must be non-negative integers", name)
		}
		for _, check := range lane.Checks {
			if _, found := result.Checks[check]; !found {
				return fmt.Errorf("lanes.%s.checks names undefined check %q", name, check)
			}
		}
		if err := validateGlobs("lanes."+name+".paths", lane.Paths); err != nil {
			return err
		}
		// Explicit true and unset have identical effective policy.
		separate := lane.SeparateReview
		if separate != nil && *separate {
			separate = nil
		}
		result.Lanes[name] = Lane{Paths: lane.Paths, Checks: lane.Checks, ChecksSet: metadata.IsDefined("lanes", name, "checks"), ReworkCap: cap, TokenBudget: lane.TokenBudget, AutoMerge: lane.AutoMerge, SeparateReview: separate}
	}
	return nil
}

func validateGlobs(field string, globs []string) error {
	for _, pattern := range globs {
		if _, err := pathglob.Compile(pattern); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
	}
	return nil
}
