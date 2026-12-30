package github

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// DefaultTip reads the current GitHub tip of the branch selected when the
// client was constructed (the default branch for ordinary work, or the run
// target for epic work). It does not fetch or change local refs.
func (client *Client) DefaultTip(ctx context.Context) (string, error) {
	data, err := client.api(ctx, "git/ref/heads/"+url.PathEscape(client.branch), "{ref, object: {type: .object.type, sha: .object.sha}}")
	if err != nil {
		return "", err
	}
	var response struct {
		Ref    string `json:"ref"`
		Object struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"object"`
	}
	if err := requiredObject(data, &response, "ref", "object"); err != nil {
		return "", err
	}
	if response.Ref != "refs/heads/"+client.branch || response.Object.Type != "commit" || !oidPattern.MatchString(response.Object.SHA) {
		return "", unavailable(MalformedResponse, "default branch ref or commit does not match", nil)
	}
	return response.Object.SHA, nil
}

// RequireDefaultBranch confirms the repository's current default branch,
// independently of a possibly stale local origin/HEAD.
func (client *Client) RequireDefaultBranch(ctx context.Context, expected string) error {
	data, err := client.api(ctx, "", "{full_name, default_branch}")
	if err != nil {
		return err
	}
	var response struct {
		Repository string `json:"full_name"`
		Branch     string `json:"default_branch"`
	}
	if err := requiredObject(data, &response, "full_name", "default_branch"); err != nil {
		return err
	}
	if !strings.EqualFold(response.Repository, client.repo.String()) {
		return unavailable(MalformedResponse, "default branch observation is for another repository", nil)
	}
	if response.Branch == "" {
		return unavailable(MalformedResponse, "repository default branch is empty", nil)
	}
	if response.Branch != expected {
		return fmt.Errorf("GitHub default branch changed: expected %s, got %s; check the repository's default branch", expected, response.Branch)
	}
	return nil
}
