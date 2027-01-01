// Package epicreview records evidence for a whole pre-approved epic. Its
// bindings are exact commits, independent of the patch fingerprints and
// waivers used for individual tasks.
package epicreview

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type Binding struct {
	EpicID     string `json:"epic_id"`
	RunID      string `json:"run_id"`
	ApprovalID string `json:"approval_id"`
	Head       string `json:"head"`
}

type Record struct {
	ID         string                     `json:"id"`
	Kind       string                     `json:"kind"`
	Binding    Binding                    `json:"binding"`
	Landing    *epicrecord.LandingBinding `json:"landing,omitempty"`
	Evidence   *Prerequisites             `json:"evidence,omitempty"`
	Assessment *Assessment                `json:"assessment,omitempty"`
	Review     *reviewrecord.Input        `json:"review,omitempty"`
	Rollback   string                     `json:"rollback,omitempty"`
	RecordedBy string                     `json:"recorded_by"`
	At         string                     `json:"at"`
}

const (
	Primary  = "primary"
	Separate = "separate"
	Judge    = "judge"
	Rollback = "rollback"
)

var oid = regexp.MustCompile(mergerecord.CommitSHAPattern)

func (b Binding) Valid() bool {
	return b.EpicID != "" && b.RunID != "" && b.ApprovalID != "" && oid.MatchString(b.Head)
}

func (r Record) Validate() error {
	if !strings.HasPrefix(r.ID, "ELR-") || len(r.ID) <= len("ELR-") || !r.Binding.Valid() || !policy.Allows(r.RecordedBy, policy.WorkSet) || !validTime(r.At) {
		return fmt.Errorf("invalid epic landing review identity")
	}
	if r.Landing == nil {
		return fmt.Errorf("epic landing review %s contains a head-only record from an earlier rehearsal build; use a fresh rehearsal ledger", r.ID)
	}
	if !r.Landing.Valid() || ReviewBinding(*r.Landing) != r.Binding {
		return fmt.Errorf("whole-epic review differs from its landing binding")
	}
	if r.Kind == Primary {
		if r.Assessment == nil || r.Review == nil {
			return fmt.Errorf("primary epic review requires its assessment")
		}
		if err := r.Assessment.validate(r.Review.Verdict); err != nil {
			return err
		}
	} else if r.Assessment != nil {
		return fmt.Errorf("assessment requires an exact primary landing review")
	}
	if r.Kind == Rollback {
		if r.Review != nil || strings.TrimSpace(r.Rollback) == "" {
			return fmt.Errorf("rollback receipt requires a rollback plan")
		}
		return nil
	}
	if r.Review == nil || r.Rollback != "" || r.Kind != r.Review.Stream {
		return fmt.Errorf("epic review requires matching review input")
	}
	if err := r.Review.Validate(); err != nil {
		return err
	}
	if len(r.Review.Dispositions) != 0 || r.Review.LaneRaise != nil {
		return fmt.Errorf("epic review cannot dispose of task findings or raise its lane")
	}
	if r.Kind == Judge {
		return nil
	}
	if !slices.Contains(r.Review.Profiles, "code") {
		return fmt.Errorf("epic review requires the code profile")
	}
	major := slices.ContainsFunc(r.Review.Findings, func(f reviewrecord.FindingInput) bool { return f.Severity == "major" })
	if (r.Review.Verdict == "CHANGES") != major {
		return fmt.Errorf("epic review verdict disagrees with major findings")
	}
	return nil
}

func validTime(at string) bool {
	t, err := time.Parse(time.RFC3339, at)
	return err == nil && !t.IsZero() && strings.HasSuffix(at, "Z")
}

// Answer is the person's first decision on the page containing this judge
// receipt. The landing-decision command owns writing it along with its
// decision. This receipt controls disclosure and grants no landing permission.
type Answer struct {
	JudgeID  string  `json:"judge_id"`
	Binding  Binding `json:"binding"`
	Decision string  `json:"decision"`
	Actor    string  `json:"actor"`
	Reason   string  `json:"reason"`
	At       string  `json:"at"`
}

func (a Answer) Validate() error {
	if a.JudgeID == "" || !a.Binding.Valid() || !policy.Allows(a.Actor, policy.PersonDecisions) || strings.TrimSpace(a.Reason) == "" || !validTime(a.At) {
		return fmt.Errorf("invalid epic landing review answer")
	}
	switch a.Decision {
	case "accept", "send-back", "refuse":
		return nil
	default:
		return fmt.Errorf("epic landing review answer must accept, send back or refuse")
	}
}
