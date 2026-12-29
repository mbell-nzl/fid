package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/lockguard"
	"github.com/spf13/cobra"
)

func confirmChangedRun(cmd *cobra.Command, reader *bufio.Reader, p epicwork.PreApprovalPreview) ([]epicwork.TaskAnswer, bool, error) {
	if err := writeReapprovalPreview(cmd, p); err != nil {
		return nil, false, err
	}
	answers := []epicwork.TaskAnswer{}
	for _, choice := range p.Choices {
		options := "yes current"
		if choice.Previous != nil && !choice.Previous.Missing {
			options = "yes previous / yes current"
		}
		if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "%s still counts and brief version (%s): ", cli.EscapeControlText(choice.TaskID), options); err != nil {
			return nil, false, err
		}
		line, err := readReapprovalLine(reader)
		if err != nil {
			return nil, false, err
		}
		version, yes := strings.CutPrefix(line, "yes ")
		if !yes || version != "previous" && version != "current" {
			return nil, false, nil
		}
		if _, err := choice.Confirm(version); err != nil {
			return nil, false, err
		}
		answers = append(answers, epicwork.TaskAnswer{TaskID: choice.TaskID, Counts: true, BriefVersion: version})
	}
	if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Type %s to re-approve and confirm: ", cli.EscapeControlText(p.Plan.EpicID)); err != nil {
		return nil, false, err
	}
	line, err := readReapprovalLine(reader)
	return answers, line == p.Plan.EpicID, err
}

func readReapprovalLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadString('\n')
	if errors.Is(err, io.EOF) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read epic re-approval confirmation: %w", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}

func writeReapprovalPreview(cmd *cobra.Command, p epicwork.PreApprovalPreview) error {
	if err := lockguard.Check("blocking terminal prompt"); err != nil {
		return err
	}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr()).write(func(w io.Writer, r display.Renderer, width int) error {
		lines := []string{display.TopBorder(r.Colorize(display.RoleHeader, "fid epic pre-approve"), "", width)}
		row := func(text string) {
			for _, part := range display.Wrap(cli.EscapeControlText(text), width-4, width-4) {
				lines = append(lines, "  "+part)
			}
		}
		row("Re-approve run " + p.Prior.ID + " · since " + p.Prior.ApprovalID)
		row("Plan documents and green push CI at " + p.Base.Ref + " " + p.Base.Commit)
		lines = append(lines, "", "  "+r.Colorize(display.RoleHeader, "CHANGES SINCE PRE-APPROVAL"))
		for _, change := range p.Plan.Changes {
			row(change)
		}
		for _, change := range p.Delta {
			row(change)
		}
		if len(p.Choices) != 0 {
			lines = append(lines, "", "  "+r.Colorize(display.RoleHeader, "STARTED OR BUILT TASKS"))
			for _, choice := range p.Choices {
				row(choice.TaskID + " · " + choice.State)
				row("Previous brief: " + briefVersionText(choice.Previous))
				row("Current brief: " + briefVersionText(&choice.Current))
			}
			row("If any work no longer counts, send the epic back for a fix, or refuse it.")
		}
		lines = append(lines, "")
		row("By confirming, you confirm that no task needs an earlier task installed first.")
		lines = append(lines, display.BottomBorder(width))
		_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
		return err
	})
}

func briefVersionText(brief *epicplan.ApprovedBrief) string {
	if brief == nil || brief.Missing {
		return "unavailable"
	}
	if brief.Path == "" {
		return "no linked brief"
	}
	return brief.Path + " · " + brief.Commit + " · " + brief.Digest
}
