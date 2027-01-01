package epicrecord

import "regexp"

// LandingBinding identifies one version of a pre-approved epic and the
// default-branch policy and tree it was tested against.
type LandingBinding struct {
	EpicID     string `json:"epic_id"`
	RunID      string `json:"run_id"`
	ApprovalID string `json:"approval_id"`
	Head       string `json:"head"`
	Base       string `json:"base"`
	Tree       string `json:"tree"`
}

var landingOID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

func (b LandingBinding) Valid() bool {
	return b.EpicID != "" && b.RunID != "" && b.ApprovalID != "" &&
		landingOID.MatchString(b.Head) && landingOID.MatchString(b.Base) && landingOID.MatchString(b.Tree)
}
