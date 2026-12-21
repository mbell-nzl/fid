package main

import (
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["merge record"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["merge clear"] = rootFlagCapability{Project: true, JSON: true}
}

func newAutomaticMergeCommand() *cobra.Command {
	parent := &cobra.Command{Use: "merge", Short: "Record automatic merge attribution and clear a project stop"}
	var actor, head, handoff string
	record := &cobra.Command{Use: "record <task>", Short: "Record the loop's intent to merge a ready hand-off", Args: canonicalExactArgs("merge.record", 1), RunE: func(cmd *cobra.Command, args []string) error {
		for _, flag := range []string{"actor", "head", "handoff"} {
			if err := requireCanonicalFlag(cmd, "merge.record", flag); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return reviewFailure(cmd, "merge.record", err, "")
		}
		r, err := mergework.RecordAutomatic(mergework.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, TaskID: args[0], Actor: actor, Clock: commandDisplayEnvironment(cmd).now}, handoff, head)
		if err != nil {
			return reviewFailure(cmd, "merge.record", err, "")
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		fields := map[string]any{}
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		return writeAutomaticReceipt(cmd, "merge.record", fields, "Recorded automatic merge intent for "+args[0])
	}}
	record.Flags().StringVar(&actor, "actor", "", "Agent performing the merge")
	record.Flags().StringVar(&head, "head", "", "Exact hand-off head to merge")
	record.Flags().StringVar(&handoff, "handoff", "", "Exact hand-off ID to merge")
	var person, reason string
	clear := &cobra.Command{Use: "clear", Short: "Clear the project's automatic merge stop with a person's reason", Args: canonicalExactArgs("merge.clear", 0), RunE: func(cmd *cobra.Command, _ []string) error {
		for _, flag := range []string{"actor", "reason"} {
			if err := requireCanonicalFlag(cmd, "merge.clear", flag); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return automaticMergeFailure(cmd, "merge.clear", err)
		}
		fields, err := mergework.ClearAutomatic(mergework.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, Actor: person, Clock: commandDisplayEnvironment(cmd).now}, reason)
		if err != nil {
			return automaticMergeFailure(cmd, "merge.clear", err)
		}
		return writeAutomaticReceipt(cmd, "merge.clear", fields, "Cleared automatic merge stop: "+reason)
	}}
	clear.Flags().StringVar(&person, "actor", "", "Person clearing the stop")
	clear.Flags().StringVar(&reason, "reason", "", "Explain why automatic merges may resume")
	parent.AddCommand(record, clear)
	return parent
}

func writeAutomaticReceipt(cmd *cobra.Command, operation string, fields map[string]any, message string) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), operation, fields, nil)
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), cli.EscapeControlText(message))
	return err
}

func automaticMergeFailure(cmd *cobra.Command, operation string, err error) error {
	if _, handled, classifyErr := personDecisionFailure(operation, err); handled || classifyErr != nil {
		return renderHoldFailure(cmd, operation, err)
	}
	return reviewFailure(cmd, operation, err, "")
}
