// Package epicmerge holds the receipts for task merges under a pre-approval.
// It is shared by the writer and historical journal admission.
package epicmerge

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type Request struct {
	HandoffID string                `json:"handoff_id"`
	PR        string                `json:"pr"`
	Head      string                `json:"head"`
	Base      string                `json:"base"`
	Target    epicrecord.TaskTarget `json:"target"`
}

// Permit is the fresh local and remote evidence for one proposed merge.
type Permit struct {
	UpdateCI             []github.WorkflowRun `json:"update_ci,omitempty"`
	RepairResolution     string               `json:"repair_resolution,omitempty"`
	RepairPaths          []string             `json:"repair_paths,omitempty"`
	Update               *epicrun.Update      `json:"update,omitempty"`
	Request              Request              `json:"request"`
	TaskID               string               `json:"task_id"`
	Actor                string               `json:"actor"`
	ApprovalID           string               `json:"approval_id"`
	Repository           string               `json:"repository"`
	Tree                 string               `json:"tree"`
	Default              policy.Source        `json:"default"`
	TargetBlockedPaths   []string             `json:"target_blocked_paths"`
	PolicyDigest         string               `json:"policy_digest"`
	Policy               policy.Effective     `json:"policy"`
	Binding              reviewrecord.Binding `json:"binding"`
	Lane                 string               `json:"lane"`
	CheckLane            string               `json:"check_lane"`
	WaiverID             string               `json:"waiver_id"`
	ReviewIDs            []string             `json:"review_ids"`
	CheckIDs             []string             `json:"check_ids"`
	RequiredGitHubChecks []string             `json:"required_github_checks"`
	RollbackDigest       string               `json:"rollback_digest"`
	DefaultCI            []github.WorkflowRun `json:"default_ci"`
	CI                   github.EpicCI        `json:"ci"`
}

const Attribution = "epic-pre-approval"

// Attempt is written before a merge request may be sent. It identifies the
// agent's action under the approval, with no individual person decision.
type Attempt struct {
	ID          string `json:"id"`
	Attribution string `json:"attribution"`
	Method      string `json:"method"`
	At          string `json:"at"`
	Permit      Permit `json:"permit"`
}

// Observation retains GitHub's independently read merge facts, including
// a mismatch. InEpic is true only when the facts and reservation allow the
// task's state change in that same event.
type Observation struct {
	ID              string             `json:"id"`
	AttemptID       string             `json:"attempt_id"`
	Actor           string             `json:"actor"`
	At              string             `json:"at"`
	PR              string             `json:"pr"`
	Repository      string             `json:"repository"`
	State           string             `json:"state"`
	Branch          string             `json:"branch"`
	Head            string             `json:"head"`
	Commit          github.CommitFacts `json:"commit"`
	TargetTip       string             `json:"target_tip"`
	CrossRepository bool               `json:"cross_repository"`
	MergedAt        string             `json:"merged_at"`
	InEpic          bool               `json:"in_epic"`
}

var oid = regexp.MustCompile(mergerecord.CommitSHAPattern)
var digest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (o Observation) Validate(a Attempt) error {
	p := a.Permit
	expected, err := github.ParsePRURL(p.Request.PR)
	actual, actualErr := github.ParsePRURL(o.PR)
	if err != nil || actualErr != nil || expected != actual || o.Repository != p.Repository {
		return fmt.Errorf("epic task merge observation differs from the attempted PR")
	}
	if o.ID == "" || o.AttemptID != a.ID || !strings.HasPrefix(o.Actor, "agent:") || !policy.Allows(o.Actor, policy.WorkSet) {
		return fmt.Errorf("invalid epic task merge observation identity")
	}
	if strings.TrimSpace(o.Branch) == "" || !oid.MatchString(o.Head) || !validTime(o.At) {
		return fmt.Errorf("invalid epic task merge observation branch, head or time")
	}
	switch o.State {
	case "MERGED":
		if !oid.MatchString(o.TargetTip) || !o.Commit.Valid() || !validTime(o.MergedAt) {
			return fmt.Errorf("invalid GitHub merge commit, branch tip or merge time")
		}
	case "CLOSED":
		if o.TargetTip != "" || o.Commit.SHA != "" || o.Commit.Tree != "" || o.Commit.Parents != nil || o.MergedAt != "" {
			return fmt.Errorf("closed unmerged PR has merge facts")
		}
	default:
		return fmt.Errorf("epic task merge observation requires a merged or closed PR")
	}
	return nil
}

func validTime(value string) bool {
	at, err := time.Parse(time.RFC3339, value)
	return err == nil && !at.IsZero() && strings.HasSuffix(value, "Z")
}

func (o Observation) Matches(a Attempt) bool {
	p := a.Permit
	attempted, attemptErr := time.Parse(time.RFC3339, a.At)
	merged, mergeErr := time.Parse(time.RFC3339, o.MergedAt)
	// Both clocks report seconds and permission requires an open PR. Allow
	// equality at that resolution. With unknown clock skew, an earlier
	// reported merge requires reconciliation; there is no safe grace period.
	return attemptErr == nil && mergeErr == nil && !merged.Before(attempted) &&
		o.State == "MERGED" && o.Branch == p.Request.Target.Branch && !o.CrossRepository && o.Head == p.Request.Head &&
		o.Commit.Tree == p.Tree && slices.Equal(o.Commit.Parents, []string{p.Request.Base, p.Request.Head}) &&
		o.TargetTip == o.Commit.SHA
}
