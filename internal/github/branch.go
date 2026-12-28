package github

import (
	"context"
	"net/url"
)

// DefaultTip reads the current GitHub default-ref tip for the locally known
// default branch. It does not fetch or change local refs.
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
