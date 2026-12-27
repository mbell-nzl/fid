package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/spf13/cobra"
)

type rootFlagCapability struct {
	Project bool
	JSON    bool
}

// rootFlagCapabilities is the sole registry for leaves whose fid-cli.v2
// transport has migrated. Task 3 registers project.init after its transport is
// available; until then both global flags fail closed for every leaf.
var rootFlagCapabilities = map[string]rootFlagCapability{}

type commandWorkingDirectoryKey struct{}

func execute() error {
	cmd, err := newRootCommand()
	if err != nil {
		return err
	}
	return cmd.Execute()
}

func newRootCommand() (*cobra.Command, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("resolve command working directory: %w", err)
	}
	return newRootCommandAt(workingDirectory), nil
}

func newRootCommandAt(workingDirectory string) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "fid",
		Version:       buildVersion(),
		Short:         "Track local-first work with receipts for agent-written code",
		Long:          "fid is a local-first work ledger with receipts for agent-written code.\n\nStart with `fid status`: what needs you, recent merges, work in progress and what's ready.",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	cmd.Flags().Bool("version", false, "Print the build's VCS revision, commit time and modified status")
	cmd.SetVersionTemplate("fid {{.Version}}\n")
	cmd.SetContext(context.WithValue(context.Background(), commandWorkingDirectoryKey{}, workingDirectory))
	cmd.PersistentPreRunE = rejectUnavailableRootFlags(cmd)
	cmd.PersistentFlags().String("project", "", "Use this fid project root")
	cmd.PersistentFlags().Bool("json", false, "Emit fid-cli.v2 JSON")

	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	cmd.AddCommand(newActivityCommand())

	cmd.AddCommand(newBackupCommand())
	cmd.AddCommand(newRestoreCommand())

	cmd.AddCommand(newArtifactCommand())

	cmd.AddCommand(newExportCommand())

	cmd.AddCommand(newInitCommand())

	cmd.AddCommand(newIssueCommand())
	cmd.AddCommand(newJournalCommand())
	cmd.AddCommand(newLabelCommand())
	cmd.AddCommand(newLinkCommand())
	cmd.AddCommand(newMaintenanceCommand())
	cmd.AddCommand(newNextCommand(nil))
	cmd.AddCommand(newReviewCommand())
	cmd.AddCommand(newFindingCommand())
	cmd.AddCommand(newApproveCommandWithTerminal(nil))
	cmd.AddCommand(newEpicCommandWithTerminal(nil))
	cmd.AddCommand(newMergeHoldCommand())
	cmd.AddCommand(newAutomaticMergeCommand())
	cmd.AddCommand(newWaiveCommandWithTerminal(nil))
	cmd.AddCommand(newAnswerCommand())
	cmd.AddCommand(newAcceptCommand())
	cmd.AddCommand(newReworkCommand())
	for _, name := range []string{"heartbeat", "park", "takeover"} {
		cmd.AddCommand(newHoldCommand(name))
	}

	cmd.AddCommand(newRebuildCommand())

	cmd.AddCommand(newShowCommand())
	cmd.AddCommand(newSQLCommand())

	cmd.AddCommand(newStatusCommand())
	cmd.AddCommand(newStartCommand())
	cmd.AddCommand(newHandoffCommand())
	cmd.AddCommand(newDoneCommand(nil))
	cmd.AddCommand(newCheckCommand())
	cmd.AddCommand(newUsageCommand())

	configureRootHelpGroups(cmd)
	installCommandGroups(cmd)
	installLeafGrammar(cmd)

	return cmd
}

func configureRootHelpGroups(cmd *cobra.Command) {
	for _, group := range []struct {
		id, title string
		commands  []string
	}{
		{"observe", "See where things stand:", []string{"activity", "artifact", "journal", "show", "sql", "status"}},
		{"plan", "Plan work:", []string{"issue", "label", "link"}},
		{"work", "Work a task (agents and the loop):", []string{"check", "done", "handoff", "heartbeat", "merge", "next", "park", "review", "start", "usage"}},
		{"decide", "Decide as a person:", []string{"accept", "answer", "approve", "epic", "finding", "hold", "rework", "takeover", "waive"}},
		{"ledger", "Look after the ledger:", []string{"backup", "export", "init", "maintenance", "rebuild", "restore"}},
	} {
		cmd.AddGroup(&cobra.Group{ID: group.id, Title: group.title})
		for _, child := range cmd.Commands() {
			if slices.Contains(group.commands, child.Name()) {
				child.GroupID = group.id
			}
		}
	}
}

func commandWorkingDirectory(cmd *cobra.Command) (string, error) {
	workingDirectory, ok := cmd.Root().Context().Value(commandWorkingDirectoryKey{}).(string)
	if !ok || strings.TrimSpace(workingDirectory) == "" {
		return "", fmt.Errorf("resolve workspace root: command working directory is unavailable")
	}
	return workingDirectory, nil
}

func rejectUnavailableRootFlags(root *cobra.Command) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, _ []string) error {
		if command.HasSubCommands() {
			return nil
		}
		capability := rootFlagCapabilities[rootCommandKey(command)]
		for _, flag := range []struct {
			name    string
			enabled bool
		}{
			{"project", capability.Project},
			{"json", capability.JSON},
		} {
			if root.PersistentFlags().Changed(flag.name) && !flag.enabled {
				if diagnosticLeaf(command) {
					err := fmt.Errorf("--%s is not available for %s until its fid-cli.v2 transport is migrated", flag.name, rootCommandKey(command))
					if writeErr := renderDiagnosticFailure(command, err, cli.CodeInvalidArgument, map[string]any{
						"argument": "--" + flag.name, "allowed": allowedLocalFlags(command),
					}, ""); writeErr != nil {
						return writeErr
					}
					return err
				}
				spelling := "--" + flag.name
				return writeGrammarFailure(command, leafOperation(command), cli.CodeInvalidArgument,
					fmt.Sprintf("%s is not available for %s", spelling, rootCommandKey(command)),
					map[string]any{"argument": spelling, "value": spelling, "allowed": allowedLocalFlags(command)})
			}
		}
		return nil
	}
}

// installCommandGroups makes unknown words reach one validator at every depth.
// Cobra otherwise treats a non-runnable group with arguments as a help request.
func installCommandGroups(command *cobra.Command) {
	if !command.HasSubCommands() {
		return
	}
	command.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		allowed := []string{}
		for _, child := range cmd.Commands() {
			if child.IsAvailableCommand() || child.Name() == "help" {
				allowed = append(allowed, child.Name())
			}
		}
		sort.Strings(allowed)
		return writeGrammarFailure(cmd, rootCommandOperation(cmd), cli.CodeOperationUnavailable,
			fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath()),
			map[string]any{"argument": "command", "value": args[0], "allowed": allowed})
	}
	command.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }
	for _, child := range command.Commands() {
		installCommandGroups(child)
	}
}

func rootCommandOperation(cmd *cobra.Command) string {
	return strings.ReplaceAll(rootCommandKey(cmd), " ", ".")
}

func rootCommandKey(command *cobra.Command) string {
	return strings.TrimPrefix(command.CommandPath(), "fid ")
}
