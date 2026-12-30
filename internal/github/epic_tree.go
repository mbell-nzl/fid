package github

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"time"
)

type treeArtifact struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Expired   *bool     `json:"expired"`
	CreatedAt time.Time `json:"created_at"`
}

func (client *Client) epicTestedTree(ctx context.Context, pr PullRequest, run WorkflowRun, quality epicJob, tree string) (EpicCI, error) {
	pages, err := client.epicPages(ctx, fmt.Sprintf("actions/runs/%d/artifacts?per_page=100", run.ID))
	if err != nil {
		return EpicCI{}, err
	}
	artifacts, err := epicCollection[treeArtifact](pages, "artifacts")
	if err != nil {
		return EpicCI{}, err
	}
	var artifact treeArtifact
	for _, candidate := range artifacts {
		if candidate.Name != "ci-tree-"+tree {
			continue
		}
		if artifact.ID != 0 || candidate.ID <= 0 || candidate.Expired == nil || *candidate.Expired || candidate.CreatedAt.Before(quality.StartedAt) || candidate.CreatedAt.After(quality.CompletedAt) {
			return EpicCI{}, fmt.Errorf("CI tested-tree artifact is ambiguous, expired or outside the current quality job")
		}
		artifact = candidate
	}
	if artifact.ID == 0 {
		return EpicCI{}, fmt.Errorf("CI has no artifact for the reviewed tree %s", tree)
	}
	data, err := client.request(ctx, []string{"api", "--hostname", "github.com", "--method", "GET", fmt.Sprintf("repos/%s/actions/artifacts/%d/zip", client.repo.String(), artifact.ID)}, false)
	if err != nil {
		return EpicCI{}, err
	}
	commit, err := testedTreeCommit(data, run.URL, tree)
	if err != nil {
		return EpicCI{}, err
	}
	if err := client.requireTestedMerge(ctx, commit, tree, pr.BaseSHA, pr.HeadSHA); err != nil {
		return EpicCI{}, err
	}
	return EpicCI{RunID: run.ID, Attempt: run.Attempt, ArtifactID: artifact.ID, TestedCommit: commit, Tree: tree}, nil
}

// Read the tiny attestation written by the protected CI workflow, without
// extracting arbitrary files or trusting an artifact name as tree evidence.
func testedTreeCommit(data []byte, runURL, tree string) (string, error) {
	const limit = 4096
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) != 1 || archive.File[0].Name != "ci-tree.json" || archive.File[0].UncompressedSize64 > limit {
		return "", fmt.Errorf("invalid CI tested-tree archive")
	}
	file, err := archive.File[0].Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(body) > limit {
		return "", fmt.Errorf("invalid CI tested-tree artifact content")
	}
	var receipt struct {
		Tree   string `json:"tree"`
		Commit string `json:"commit"`
		Run    string `json:"run"`
	}
	if err := requiredObject(body, &receipt, "tree", "commit", "run"); err != nil {
		return "", err
	}
	if receipt.Tree != tree || receipt.Run != runURL || !oidPattern.MatchString(receipt.Commit) {
		return "", fmt.Errorf("CI tested-tree artifact differs from the reviewed tree or run")
	}
	return receipt.Commit, nil
}

// CommitFacts are the immutable GitHub commit identity, tree and ordered parents.
type CommitFacts struct {
	SHA     string   `json:"sha"`
	Tree    string   `json:"tree"`
	Parents []string `json:"parents"`
}

func (c CommitFacts) Valid() bool {
	if !oidPattern.MatchString(c.SHA) || !oidPattern.MatchString(c.Tree) || c.Parents == nil {
		return false
	}
	for _, parent := range c.Parents {
		if !oidPattern.MatchString(parent) {
			return false
		}
	}
	return true
}

func (client *Client) Commit(ctx context.Context, commit string) (CommitFacts, error) {
	if !oidPattern.MatchString(commit) {
		return CommitFacts{}, fmt.Errorf("invalid commit identity")
	}
	data, err := client.api(ctx, "git/commits/"+commit, "{sha, tree: .tree.sha, parents: [.parents[].sha]}")
	if err != nil {
		return CommitFacts{}, err
	}
	var observed CommitFacts
	if err := requiredObject(data, &observed, "sha", "tree", "parents"); err != nil {
		return CommitFacts{}, err
	}
	if observed.SHA != commit || !observed.Valid() {
		return CommitFacts{}, fmt.Errorf("invalid GitHub commit identity, tree or parents")
	}
	return observed, nil
}

func (client *Client) requireTestedMerge(ctx context.Context, commit, tree, base, head string) error {
	observed, err := client.Commit(ctx, commit)
	if err != nil {
		return err
	}
	if observed.Tree != tree || !slices.Equal(observed.Parents, []string{base, head}) {
		return fmt.Errorf("CI tested merge has different parents or tree from the proposed merge")
	}
	return nil
}
