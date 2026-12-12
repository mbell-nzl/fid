package config

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

const ConfigVersion = 1

type ProjectConfig struct {
	ProjectID    string
	IssuePrefix  string
	ArtifactRoot string
}

func NewDefaultProjectConfig(prefix string) (ProjectConfig, error) {
	id, err := newProjectID()
	if err != nil {
		return ProjectConfig{}, err
	}
	return ProjectConfig{
		ProjectID:    id,
		IssuePrefix:  prefix,
		ArtifactRoot: "artifacts",
	}, nil
}

func ReadProjectConfig(path string) (ProjectConfig, error) {
	file, err := os.Open(path)
	if err != nil {
		return ProjectConfig{}, fmt.Errorf("open project config %q: %w", path, err)
	}
	defer closeConfigFile(file)

	scanner := bufio.NewScanner(file)
	section := ""
	values := make(map[string]string)
	seenSections := make(map[string]bool)
	for scanner.Scan() {
		line := normalizeLine(scanner.Text())
		if line == "" {
			continue
		}
		if isSection(line) {
			section = strings.Trim(line, "[]")
			if !isAllowedSection(section) || seenSections[section] {
				return ProjectConfig{}, fmt.Errorf("parse project config %q: unsupported or duplicate section %q", path, section)
			}
			seenSections[section] = true
			continue
		}
		key, value, ok := splitAssignment(line)
		if !ok {
			return ProjectConfig{}, fmt.Errorf("parse project config %q: invalid line %q", path, line)
		}
		name := key
		if section != "" {
			name = section + "." + key
		}
		if !isAllowedConfigKey(section, key) {
			return ProjectConfig{}, fmt.Errorf("parse project config %q: unsupported key %q", path, name)
		}
		if _, duplicate := values[name]; duplicate {
			return ProjectConfig{}, fmt.Errorf("parse project config %q: duplicate key %q", path, name)
		}
		values[name] = value
	}
	if err := scanner.Err(); err != nil {
		return ProjectConfig{}, fmt.Errorf("scan project config %q: %w", path, err)
	}
	project, err := parseProjectConfigValues(values)
	if err != nil {
		return ProjectConfig{}, fmt.Errorf("parse project config %q: %w", path, err)
	}
	if err := validateProjectConfig(project, filepath.Dir(path)); err != nil {
		return ProjectConfig{}, fmt.Errorf("parse project config %q: %w", path, err)
	}
	return project, nil
}

func projectConfigContents(project ProjectConfig) string {
	return fmt.Sprintf(`config_version = 1

[project]
id = %q
issue_prefix = %q

[storage]
artifact_root = %q
`, project.ProjectID, project.IssuePrefix, project.ArtifactRoot)
}

func newProjectID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate project identity: %w", err)
	}
	return "project-" + hex.EncodeToString(bytes), nil
}

func isAllowedSection(section string) bool {
	return section == "project" || section == "storage" || section == "executor_limits" || section == "maintenance"
}

func isAllowedConfigKey(section, key string) bool {
	switch section {
	case "":
		return key == "config_version"
	case "project":
		return key == "id" || key == "issue_prefix"
	case "storage":
		return key == "artifact_root"
	// Retired keys remain readable for configs written since v0.2.0. Their
	// values are deliberately neither parsed nor used by ProjectConfig.
	case "executor_limits":
		return key == "max_output_bytes" || key == "max_excerpt_bytes"
	case "maintenance":
		return key == "abandoned_attempt_grace_seconds"
	default:
		return false
	}
}

func parseProjectConfigValues(values map[string]string) (ProjectConfig, error) {
	version, err := parseRequiredInt(values, "config_version", 1, 1)
	if err != nil || version != ConfigVersion {
		return ProjectConfig{}, fmt.Errorf("config_version must be the integer %d", ConfigVersion)
	}
	id, err := parseRequiredString(values, "project.id")
	if err != nil {
		return ProjectConfig{}, err
	}
	prefix, err := parseRequiredString(values, "project.issue_prefix")
	if err != nil {
		return ProjectConfig{}, err
	}
	artifactRoot, err := parseRequiredString(values, "storage.artifact_root")
	if err != nil {
		return ProjectConfig{}, err
	}
	return ProjectConfig{id, prefix, artifactRoot}, nil
}

func parseRequiredString(values map[string]string, key string) (string, error) {
	value, ok := values[key]
	if !ok {
		return "", fmt.Errorf("missing %s", key)
	}
	parsed, err := parseQuotedString(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}
	return parsed, nil
}

func parseRequiredInt(values map[string]string, key string, minimum, maximum int64) (int64, error) {
	value, ok := values[key]
	if !ok {
		return 0, fmt.Errorf("missing %s", key)
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, fmt.Errorf("%s must be an integer from %d to %d", key, minimum, maximum)
	}
	return parsed, nil
}

func validateProjectConfig(project ProjectConfig, fidRoot string) error {
	if err := ValidatePortableProjectConfig(project); err != nil {
		return err
	}
	return validateArtifactRoot(project.ArtifactRoot, fidRoot)
}

// ValidatePortableProjectConfig checks values without consulting a filesystem.
func ValidatePortableProjectConfig(project ProjectConfig) error {
	if !isOpaqueProjectID(project.ProjectID) {
		return fmt.Errorf("project.id must be non-empty ASCII and at most 128 bytes")
	}
	if err := ValidateIssuePrefix(project.IssuePrefix); err != nil {
		return err
	}
	return nil
}

func isOpaqueProjectID(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if character < 0x21 || character > 0x7e {
			return false
		}
	}
	return true
}

func isIssuePrefix(value string) bool {
	if len(value) < 1 || len(value) > 16 {
		return false
	}
	for index, character := range value {
		if character >= 'A' && character <= 'Z' {
			continue
		}
		if index > 0 && character >= '0' && character <= '9' {
			continue
		}
		return false
	}
	return true
}

func ValidateIssuePrefix(value string) error {
	if !isIssuePrefix(value) {
		return fmt.Errorf("project.issue_prefix must match ^[A-Z][A-Z0-9]{0,15}$")
	}
	return nil
}

func validateArtifactRoot(value, fidRoot string) error {
	if !utf8.ValidString(value) || len(value) == 0 || len(value) > 4096 || filepath.IsAbs(value) || value == "." || filepath.Clean(value) != value {
		return fmt.Errorf("storage.artifact_root must be a normalized project-relative path")
	}
	for _, part := range strings.Split(value, string(filepath.Separator)) {
		if part == ".." {
			return fmt.Errorf("storage.artifact_root must not escape the ledger directory")
		}
	}
	path := fidRoot
	for _, part := range strings.Split(value, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				break
			}
			return fmt.Errorf("inspect storage.artifact_root: %w", err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("resolve storage.artifact_root: %w", err)
		}
		relative, err := filepath.Rel(fidRoot, resolved)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return fmt.Errorf("storage.artifact_root symlink escapes the ledger directory")
		}
	}
	return nil
}
