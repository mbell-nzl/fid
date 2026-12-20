package approvalwork

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/approvalrecord"
	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/lockguard"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type Preview struct {
	TaskID           string
	Handoff          handoffrecord.Record
	Fingerprint      fingerprint.Result
	Diffstat         string
	Checks           []string
	Streams          map[string]string
	Majors           []reviewrecord.Finding
	Earlier          []approvalrecord.Record
	NoOtherModel     bool
	NoSeparateReview bool
}

func previewFor(conn reviewrecord.Queryer, task string, h handoffrecord.Record, fp fingerprint.Result, stat string) (Preview, error) {
	p := Preview{TaskID: task, Handoff: h, Fingerprint: fp, Diffstat: stat, Checks: []string{}, Streams: map[string]string{}, NoOtherModel: true}
	separate, err := h.SeparateReviewRequired(conn)
	if err != nil {
		return p, err
	}
	p.NoSeparateReview = h.Lane == "assured" && !separate
	for i, name := range h.RequiredChecks {
		var raw string
		if err := conn.QueryRow(`SELECT result_json FROM check_results WHERE check_id=?`, h.ResultIDs[i]).Scan(&raw); err != nil {
			return p, err
		}
		var result checkrecord.Result
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			return p, err
		}
		p.Checks = append(p.Checks, fmt.Sprintf("%s: %s · counts=%t · %s", name, result.Outcome, result.Counts, h.ResultIDs[i]))
	}
	rounds, err := reviewrecord.CurrentViews(conn, task, fp)
	if err != nil {
		return p, err
	}
	p.NoOtherModel = reviewrecord.NoOtherModelReview(task, rounds)
	for _, r := range rounds {
		freshness := "stale"
		if r.Current {
			freshness = "current"
		}
		model := r.Reviewer.Model
		if model == "" {
			model = "unknown model"
		}
		p.Streams[r.Stream] = fmt.Sprintf("%s · %s · %s · %s · %s", r.Verdict, r.Reviewer.Actor, model, freshness, r.ID)
	}
	p.Majors, err = reviewrecord.OpenMajors(conn, task)
	if err != nil {
		return p, err
	}
	p.Earlier, err = approvalrecord.Read(conn, task)
	return p, err
}

// WritePrompt writes an uncoloured preview at the fallback width.
func WritePrompt(w io.Writer, p Preview) error {
	return WritePromptWithDisplay(w, p, display.Renderer{}, time.Now(), display.DefaultBoxWidth)
}

// WritePromptWithDisplay writes all evidence in a box before the confirmation.
// The adapter resolves the destination's display settings; previews never page.
func WritePromptWithDisplay(w io.Writer, p Preview, r display.Renderer, now time.Time, width int) error {
	if err := lockguard.Check("blocking terminal prompt"); err != nil {
		return err
	}
	t := approvalText{renderer: r, width: width - 4}
	lines := []string{display.TopBorder(t.role(display.RoleHeader, "fid approve"), "", width), ""}
	line := func(value string, keep ...string) { lines = append(lines, t.prose("  ", value, keep...)...) }
	section := func(title string) { lines = append(lines, "", "  "+t.role(display.RoleHeader, title)) }
	empty := func(value string) {
		for _, part := range r.Muted(value, t.width-2) {
			lines = append(lines, "    "+part)
		}
	}
	line("Approve " + t.role(display.RoleID, p.TaskID) + " · " + t.role(display.RoleNormal, laneTitle(p.Handoff.Lane)))
	line("Hand-off " + t.role(display.RoleID, p.Handoff.ID))
	line("Base " + t.role(display.RoleID, p.Handoff.Base))
	line("Head " + t.role(display.RoleID, p.Handoff.Head))
	line("Fingerprint: " + t.role(display.RoleNormal, p.Fingerprint.Algorithm) + " · " + t.role(display.RoleID, p.Fingerprint.Fingerprint))
	section("DIFFSTAT")
	for _, s := range strings.Split(strings.TrimSuffix(p.Diffstat, "\n"), "\n") {
		var keep []string
		if separator := strings.LastIndex(s, " | "); separator >= 0 {
			keep = append(keep, cli.EscapeControlText(strings.TrimSpace(s[:separator])))
		}
		line(cli.EscapeControlText(s), keep...)
	}
	section("CHECKS")
	if len(p.Checks) == 0 {
		empty("No checks required")
	}
	for _, s := range p.Checks {
		line(t.evidence(s))
	}
	section("REVIEWS")
	streams := []string{"primary"}
	if p.Handoff.Lane == "assured" && !p.NoSeparateReview {
		streams = append(streams, "separate")
	}
	for _, stream := range streams {
		value := p.Streams[stream]
		if value == "" {
			value = "missing"
		}
		line(stream + ": " + t.evidence(value))
	}
	section("OPEN MAJORS")
	if len(p.Majors) == 0 {
		empty("No open majors")
	}
	for _, f := range p.Majors {
		line(t.role(display.RoleID, f.ID) + ": " + t.role(display.RoleNormal, f.Summary))
	}
	if p.NoOtherModel {
		for _, part := range r.Warning("no other-model review", t.width) {
			lines = append(lines, "  "+part)
		}
	}
	if p.NoSeparateReview {
		for _, part := range r.Warning("no separate review", t.width) {
			lines = append(lines, "  "+part)
		}
	}
	section("EARLIER APPROVALS")
	if len(p.Earlier) == 0 {
		empty("No earlier approvals")
	}
	for _, prior := range p.Earlier {
		state := "stale"
		if prior.Binding.Algorithm == p.Fingerprint.Algorithm && prior.Binding.Fingerprint == p.Fingerprint.Fingerprint {
			state = "current"
		}
		line(t.role(display.RoleID, prior.ID) + " · " + t.role(display.RoleID, prior.Actor) + " · " + state + " · " + t.role(display.RoleNormal, display.Clock(prior.At, now)) + " · " + t.role(display.RoleNormal, prior.Reason))
	}
	lines = append(lines, "")
	line("Approval records your decision; done still requires every gate.")
	lines = append(lines, display.BottomBorder(width))
	_, err := fmt.Fprintf(w, "%s\nType %s to approve: ", strings.Join(lines, "\n"), cli.EscapeControlText(p.TaskID))
	return err
}

type approvalText struct {
	renderer display.Renderer
	width    int
}

func (t approvalText) role(role display.Role, value string) string {
	return t.renderer.Colorize(role, cli.EscapeControlText(value))
}

// prose receives escaped text and escaped literal spans, never cutting evidence.
func (t approvalText) prose(indent, value string, keep ...string) []string {
	parts := display.Wrap(value, t.width+2-len(indent), t.width+2-len(indent), keep...)
	for i := range parts {
		parts[i] = indent + parts[i]
	}
	return parts
}

// Evidence strings are assembled by previewFor with the record ID last.
// All ledger text is escaped before applying roles.
func (t approvalText) evidence(value string) string {
	parts := strings.Split(value, " · ")
	for i := range parts {
		role := display.RoleNormal
		if i == len(parts)-1 && len(parts) > 1 || len(parts) == 5 && (i == 1 || i == 2) {
			role = display.RoleID
		}
		parts[i] = t.role(role, parts[i])
	}
	return strings.Join(parts, " · ")
}

func laneTitle(lane string) string {
	if lane == "" {
		return lane
	}
	return strings.ToUpper(lane[:1]) + lane[1:]
}
