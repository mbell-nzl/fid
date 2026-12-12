package export

import (
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/config"
)

type archiveProjectConfig struct {
	ConfigVersion int `json:"config_version"`
	Project       struct {
		ID          string `json:"id"`
		IssuePrefix string `json:"issue_prefix"`
	} `json:"project"`
	Storage struct {
		ArtifactRoot string `json:"artifact_root"`
	} `json:"storage"`
	// Decode-only compatibility fields preserve canonical historical manifests.
	// New exports omit them, and importing never applies their values.
	ExecutorLimits *struct {
		MaxOutputBytes  json.RawMessage `json:"max_output_bytes,omitempty"`
		MaxExcerptBytes json.RawMessage `json:"max_excerpt_bytes,omitempty"`
	} `json:"executor_limits,omitempty"`
	Maintenance *struct {
		AbandonedAttemptGraceSeconds json.RawMessage `json:"abandoned_attempt_grace_seconds,omitempty"`
	} `json:"maintenance,omitempty"`
}

func archiveConfig(project config.ProjectConfig) *archiveProjectConfig {
	c := &archiveProjectConfig{ConfigVersion: config.ConfigVersion}
	c.Project.ID, c.Project.IssuePrefix = project.ProjectID, project.IssuePrefix
	c.Storage.ArtifactRoot = project.ArtifactRoot
	return c
}

func (c *archiveProjectConfig) projectConfig(projectID string) (config.ProjectConfig, error) {
	if c == nil {
		return config.ProjectConfig{}, fmt.Errorf("project configuration is required")
	}
	p := config.ProjectConfig{ProjectID: c.Project.ID, IssuePrefix: c.Project.IssuePrefix, ArtifactRoot: c.Storage.ArtifactRoot}
	if c.ConfigVersion != config.ConfigVersion || p.ProjectID != projectID || !safeArchivePath(p.ArtifactRoot) {
		return config.ProjectConfig{}, fmt.Errorf("configuration identity, version or Artifact root is invalid")
	}
	if err := config.ValidatePortableProjectConfig(p); err != nil {
		return config.ProjectConfig{}, err
	}
	return p, nil
}
