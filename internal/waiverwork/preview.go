package waiverwork

import (
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/lockguard"
	"github.com/mbell-nzl/fid/internal/policy"
)

type Preview struct {
	Fingerprint  fingerprint.Result
	TaskID, Lane string
	Handoff      handoffrecord.Record
	Floor        policy.Floor
}

// WritePrompt writes an uncoloured preview at the fallback width.
func WritePrompt(w io.Writer, p Preview) error {
	return WritePromptWithDisplay(w, p, display.Renderer{}, display.DefaultBoxWidth)
}

// WritePromptWithDisplay keeps every floor and path inside the box, and the
// typed-ID prompt after it. The adapter writes directly, without a pager.
func WritePromptWithDisplay(w io.Writer, p Preview, r display.Renderer, width int) error {
	if err := lockguard.Check("blocking terminal prompt"); err != nil {
		return err
	}
	role := func(role display.Role, value string) string { return r.Colorize(role, cli.EscapeControlText(value)) }
	lines := []string{display.TopBorder(role(display.RoleHeader, "fid waive"), "", width), ""}
	line := func(value string, keep ...string) {
		for _, part := range display.Wrap(value, width-4, width-4, keep...) {
			lines = append(lines, "  "+part)
		}
	}
	line("Waive " + role(display.RoleID, p.TaskID) + " · " + role(display.RoleNormal, laneTitle(p.Handoff.Lane)) + " → " + role(display.RoleNormal, laneTitle(p.Lane)))
	lines = append(lines, "")
	for _, floor := range []struct {
		label string
		lane  *string
		paths []string
	}{{"Floor", p.Floor.Lane, p.Floor.Paths}, {"Hard floor", p.Floor.HardFloor, p.Floor.HardPaths}} {
		lane := "none"
		if floor.lane != nil {
			lane = laneTitle(*floor.lane)
		}
		paths := make([]string, len(floor.paths))
		for i, path := range floor.paths {
			paths[i] = cli.EscapeControlText(path)
		}
		pathText := strings.Join(paths, ", ")
		if pathText == "" {
			pathText = "none"
		}
		line(role(display.RoleLabel, floor.label+":")+" "+role(display.RoleNormal, lane)+" · paths: "+pathText, paths...)
		lines = append(lines, "")
	}
	line(role(display.RoleLabel, "New lane:") + " " + role(display.RoleNormal, laneTitle(p.Lane)))
	lines = append(lines, display.BottomBorder(width))
	_, err := fmt.Fprintf(w, "%s\nType %s to waive: ", strings.Join(lines, "\n"), cli.EscapeControlText(p.TaskID))
	return err
}

func laneTitle(lane string) string {
	if lane == "" {
		return lane
	}
	return strings.ToUpper(lane[:1]) + lane[1:]
}
