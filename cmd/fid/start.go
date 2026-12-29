package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/holdwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() { rootFlagCapabilities["start"] = rootFlagCapability{Project: true, JSON: true} }

func newStartCommand() *cobra.Command {
	var hold, actor, key string
	cmd := &cobra.Command{Use: "start", Short: "Start the task held by this session", RunE: func(cmd *cobra.Command, _ []string) error {
		for _, flag := range []string{"hold", "actor", "idempotency-key"} {
			if err := requireCanonicalFlag(cmd, "task.start", flag); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderHoldFailure(cmd, "task.start", err)
		}
		result, err := holdwork.Start(holdwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, HoldID: hold, Actor: actor, IdempotencyKey: key, Clock: commandDisplayEnvironment(cmd).now})
		if err != nil {
			return renderHoldFailure(cmd, "task.start", err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			var event *cli.Event
			if result.EventID != "" {
				event = &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt}
			}
			return cli.WriteSuccess(cmd.OutOrStdout(), "task.start", result.Fields, event)
		}
		verb, suffix := "Started", " · "+laneLabel(result.Fields["lane"].(string))
		if target, ok := result.Fields["target"].(map[string]any); ok {
			suffix += " · target " + target["branch"].(string)
		}
		if result.EventID == "" {
			verb, suffix = "", " is already started"+suffix
		}
		return writeSessionReceipt(cmd, verb, result.Fields["task_id"].(string), suffix)
	}}
	cmd.Flags().StringVar(&hold, "hold", "", "Use this session's hold ID")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the action to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this retry key")
	return cmd
}

// Session receipts retain their sentence-shaped evidence. Lay out escaped
// text with the shared helpers before applying roles, so every continuation
// has its own colour boundary and an ID always stays whole.
func writeSessionReceipt(cmd *cobra.Command, verb, id, suffix string) error {
	plain := display.Renderer{}
	text := plain.Receipt(verb, id, "")
	escapedID := cli.EscapeControlText(id)
	if verb == "" {
		text = plain.Receipt("", "", "") + escapedID
	}
	text += cli.EscapeControlText(suffix)
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		for index, line := range display.Wrap(text, width, width-2, escapedID) {
			before, after, found := strings.Cut(line, escapedID)
			if found {
				line = r.Colorize(display.RoleSuccess, before) + r.Colorize(display.RoleID, escapedID) + r.Colorize(display.RoleSuccess, after)
			} else {
				line = r.Colorize(display.RoleSuccess, line)
			}
			if index > 0 {
				line = "  " + line
			}
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
		return nil
	})
}
