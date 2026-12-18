package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/reviewpost"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() { rootFlagCapabilities["review post"] = rootFlagCapability{Project: true, JSON: true} }

func newReviewPostCommand() *cobra.Command {
	return &cobra.Command{Use: "post <round>", Short: "Post pending canonical review comments.", Args: canonicalExactArgs("review.post", 1), RunE: func(cmd *cobra.Command, args []string) error {
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return reviewFailure(cmd, "review.post", err, "")
		}
		result, err := reviewpost.Round(cmd.Context(), root, fidmigrations.FS, args[0], nil)
		if err != nil {
			return reviewFailure(cmd, "review.post", err, "")
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "review.post", map[string]any{"posted": result.Posted, "pending": result.Pending}, nil)
		}
		return writeReviewPostResult(cmd, args[0], result)
	}}
}

func writeReviewPostResult(cmd *cobra.Command, round string, result reviewpost.Result) error {
	for _, id := range result.Posted {
		if err := writePersonReceipt(cmd, "Posted", id, "", nil); err != nil {
			return err
		}
	}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		plain := display.Renderer{}
		for _, id := range result.Pending {
			lines := plain.Warning("Pending PR comment for "+id, width, id)
			if err := writeReviewPostLines(w, r, display.RoleWarning, lines, id); err != nil {
				return err
			}
			action := plain.NextStep(display.RoleWarning, "fid review post "+round, width, round)
			if err := writeReviewPostLines(w, r, display.RoleWarning, action, round); err != nil {
				return err
			}
		}
		if len(result.Posted) == 0 && len(result.Pending) == 0 {
			return writeReviewPostLines(w, r, display.RoleMuted, plain.Muted("No pending PR comments for "+round, width, round), round)
		}
		return nil
	})
}

func writeReviewPostLines(w io.Writer, r display.Renderer, role display.Role, lines []string, id string) error {
	for _, line := range lines {
		before, after, found := strings.Cut(line, cli.EscapeControlText(id))
		text := r.Colorize(role, line)
		if found {
			text = r.Colorize(role, before) + r.Colorize(display.RoleID, cli.EscapeControlText(id)) + r.Colorize(role, after)
		}
		if _, err := fmt.Fprintln(w, text); err != nil {
			return err
		}
	}
	return nil
}

func postFindingResponse(cmd *cobra.Command, root, finding string) {
	conn, err := reviewwork.OpenProjection(root)
	if err != nil {
		return
	}
	var round string
	err = conn.QueryRow(`SELECT round_id FROM round_findings WHERE id=?`, finding).Scan(&round)
	_ = conn.Close()
	if err == nil {
		_, _ = reviewpost.Round(cmd.Context(), root, fidmigrations.FS, round, nil)
	}
}

// Recording has already succeeded. A delivery failure stays visible offline
// in status; it must never turn the canonical write into a failed command.
func postRecordedRound(cmd *cobra.Command, root, round string) {
	_, _ = reviewpost.Round(cmd.Context(), root, fidmigrations.FS, round, nil)
}

// Reveal delivery is best effort, just like the initial round delivery.
func postRevealedJudges(cmd *cobra.Command, root, task string) {
	rounds, err := reviewwork.List(root, task)
	if err != nil {
		return
	}
	for _, r := range rounds {
		if r.Stream == "judge" && !r.Sealed {
			postRecordedRound(cmd, root, r.ID)
		}
	}
}
