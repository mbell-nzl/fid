package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

const prJSONFields = "number,url,state,mergedAt,mergeCommit,headRefOid,headRefName,baseRefName,baseRefOid,isCrossRepository,body"

type PullRequest struct {
	Number                             int64
	URL, State                         string
	Merged                             bool
	MergedAt                           *time.Time
	MergeCommit                        string
	HeadSHA, HeadRef, BaseRef, BaseSHA string
	BaseRepository                     Repository
	CrossRepository                    bool
	draft                              bool
	Body                               string
}

type prResponse struct {
	Number      int64      `json:"number"`
	URL         string     `json:"url"`
	State       string     `json:"state"`
	MergedAt    *time.Time `json:"mergedAt"`
	MergeCommit *struct {
		OID string `json:"oid"`
	} `json:"mergeCommit"`
	HeadSHA         string `json:"headRefOid"`
	HeadRef         string `json:"headRefName"`
	BaseRef         string `json:"baseRefName"`
	BaseSHA         string `json:"baseRefOid"`
	CrossRepository bool   `json:"isCrossRepository"`
	Body            string `json:"body"`
}

func (client *Client) PR(ctx context.Context, value string) (PullRequest, error) {
	return client.readPR(ctx, value, false, true, false)
}

// EpicPR requires a published, open PR in the run's own repository and target.
// On permission refusal it returns the fully validated PR facts with the
// error, so run history can account for a wrong target or an observed merge.
// Unavailable or malformed responses return no PR facts.
func (client *Client) EpicPR(ctx context.Context, value string) (PullRequest, error) {
	return client.readPR(ctx, value, true, true, false)
}

// PRAtAnyBase reads a PR in this repository even if its base changed. Only
// reconciliation and run history checks use this to test the actual target.
func (client *Client) PRAtAnyBase(ctx context.Context, value string) (PullRequest, error) {
	return client.readPR(ctx, value, false, false, false)
}

// EpicLandingPR requires an open same-repository draft targeting the default
// branch. It never publishes the draft.
func (client *Client) EpicLandingPR(ctx context.Context, value string) (PullRequest, error) {
	return client.readPR(ctx, value, true, true, true)
}

func (client *Client) readPR(ctx context.Context, value string, epic, requireTarget, requireDraft bool) (PullRequest, error) {
	identity, err := ParsePRURL(value)
	if err != nil {
		return PullRequest{}, err
	}
	if !identity.Repository.Equal(client.repo) {
		return PullRequest{}, client.repoMismatch(identity.Repository)
	}
	fields := prJSONFields
	if epic {
		fields += ",isDraft"
	}
	data, err := client.request(ctx, []string{"pr", "view", strconv.FormatInt(identity.Number, 10), "--repo", client.repo.String(), "--json", fields}, true)
	if err != nil {
		return PullRequest{}, err
	}
	pr, err := client.decodePR(data, identity)
	if err != nil {
		return PullRequest{}, err
	}
	var draft struct {
		IsDraft bool `json:"isDraft"`
	}
	if epic {
		if err := requiredObject(data, &draft, "isDraft"); err != nil {
			return PullRequest{}, err
		}
	}
	pr.draft = draft.IsDraft
	if requireTarget && pr.BaseRef != client.branch {
		err := &MismatchError{Kind: BranchMismatch, Expected: client.branch, Actual: pr.BaseRef}
		if epic {
			return pr, err
		}
		return PullRequest{}, err
	}
	if epic && (draft.IsDraft != requireDraft || pr.State != "OPEN" || pr.CrossRepository) {
		if requireDraft {
			return pr, fmt.Errorf("epic landing requires an open draft pull request in the run's repository")
		}
		return pr, fmt.Errorf("epic merge requires an open, ready pull request in the run's repository")
	}
	return pr, nil
}

func (client *Client) decodePR(data []byte, identity PRIdentity) (PullRequest, error) {
	var response prResponse
	err := requiredObject(data, &response, "number", "url", "state", "headRefOid", "headRefName", "baseRefName", "baseRefOid", "isCrossRepository", "body")
	if err != nil {
		return PullRequest{}, err
	}
	// gh's canonical PR URL names the base repository, including for fork heads.
	// headRepository and headRepositoryOwner are deliberately never consulted.
	base, err := ParsePRURL(response.URL)
	if err != nil {
		return PullRequest{}, unavailable(MalformedResponse, "invalid PR identity", err)
	}
	if !base.Repository.Equal(client.repo) {
		return PullRequest{}, client.repoMismatch(base.Repository)
	}
	if response.Number != identity.Number || base.Number != identity.Number || !oidPattern.MatchString(response.HeadSHA) || !oidPattern.MatchString(response.BaseSHA) || response.HeadRef == "" || response.BaseRef == "" {
		return PullRequest{}, unavailable(MalformedResponse, "inconsistent PR identity or commit", nil)
	}
	if err := validateMerge(response, data); err != nil {
		return PullRequest{}, err
	}
	facts := PullRequest{Number: response.Number, URL: response.URL, State: response.State, Merged: response.State == "MERGED", MergedAt: response.MergedAt,
		HeadSHA: response.HeadSHA, HeadRef: response.HeadRef, BaseRef: response.BaseRef, BaseSHA: response.BaseSHA, BaseRepository: base.Repository, CrossRepository: response.CrossRepository, Body: response.Body}
	if response.MergeCommit != nil {
		facts.MergeCommit = response.MergeCommit.OID
	}
	return facts, nil
}

func validateMerge(response prResponse, data []byte) error {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(data, &fields) // Already decoded by requiredObject.
	if _, ok := fields["mergedAt"]; !ok {
		return unavailable(MalformedResponse, "missing merge time field", nil)
	}
	if _, ok := fields["mergeCommit"]; !ok {
		return unavailable(MalformedResponse, "missing merge commit field", nil)
	}
	switch response.State {
	case "MERGED":
		if response.MergedAt == nil || response.MergedAt.IsZero() || response.MergeCommit == nil || !oidPattern.MatchString(response.MergeCommit.OID) {
			return unavailable(MalformedResponse, "merged PR lacks merge time or commit", nil)
		}
	case "OPEN", "CLOSED":
		if response.MergedAt != nil || response.MergeCommit != nil {
			return unavailable(MalformedResponse, "unmerged PR has merge facts", nil)
		}
	default:
		return unavailable(MalformedResponse, "unknown PR state", nil)
	}
	return nil
}

func (client *Client) repoMismatch(actual Repository) error {
	return &MismatchError{Kind: RepositoryMismatch, Expected: client.repo.String(), Actual: actual.String()}
}
