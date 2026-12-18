package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/artifactverify"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["artifact verify"] = rootFlagCapability{Project: true, JSON: true}
}

func newArtifactCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "artifact", Short: "Inspect retained check Artifacts"}
	cmd.AddCommand(newArtifactVerifyCommand())
	return cmd
}

func newArtifactVerifyCommand() *cobra.Command {
	var inputPath, actor, key string
	cmd := &cobra.Command{Use: "verify", Short: "Observe retained Artifact availability", Args: canonicalNoArgs("artifact.verify"), RunE: func(cmd *cobra.Command, _ []string) error {
		for _, flag := range []string{"input", "actor", "idempotency-key"} {
			if err := requireCanonicalFlag(cmd, "artifact.verify", flag); err != nil {
				return err
			}
		}
		var request artifactverify.Request
		if err := readDescriptorInput(cmd.InOrStdin(), inputPath, inputDescriptorRegistry["artifact verify"], &request); err != nil {
			return renderArtifactError(cmd, "artifact.verify", err)
		}
		workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
		if err != nil {
			return renderArtifactError(cmd, "artifact.verify", err)
		}
		result, err := artifactverify.Verify(artifactverify.Options{WorkspaceRoot: workspaceRoot, MigrationsFS: fidmigrations.FS, ActorID: actor, IdempotencyKey: key, Request: request})
		if err != nil {
			return renderArtifactError(cmd, "artifact.verify", err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "artifact.verify", map[string]any{"artifact": result.Artifact, "changed": result.Changed, "idempotency_key": result.IdempotencyKey, "replayed": result.Replayed}, &cli.Event{ID: result.EventID, OccurredAt: result.EventOccurredAt})
		}
		return renderArtifactSuccess(cmd, result.Artifact)
	}}
	cmd.Flags().StringVar(&inputPath, "input", "", "Read Artifact verification JSON input")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute verification to this actor, agent:<id> or human:<id>")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this idempotency key")
	cmd.SetFlagErrorFunc(canonicalFlagError("artifact.verify"))
	installInputDescriptor(cmd, inputDescriptorRegistry["artifact verify"])
	return cmd
}

func renderArtifactSuccess(cmd *cobra.Command, artifact artifactverify.Artifact) error {
	result := "availability: " + artifact.Availability
	if artifact.Availability != "missing" {
		return writePersonReceipt(cmd, "Verified", artifact.ID, result, nil)
	}
	// A missing retained file is an observation, not a failed command.
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		plain := display.Renderer{}
		id := cli.EscapeControlText(artifact.ID)
		for _, line := range plain.Warning("Verified "+artifact.ID+" · "+result, width, artifact.ID) {
			before, after, found := strings.Cut(line, id)
			if found {
				line = r.Colorize(display.RoleWarning, before) + r.Colorize(display.RoleID, id) + r.Colorize(display.RoleWarning, after)
			} else {
				line = r.Colorize(display.RoleWarning, line)
			}
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
		return nil
	})
}

func renderArtifactError(cmd *cobra.Command, operation string, cause error) error {
	var denied *artifactverify.DeniedActorError
	if errors.As(cause, &denied) {
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		return writeFailure(cmd, jsonMode, operation, cause, cli.CodeAuthorityDenied, denied.Error(), nil, map[string]any{"actor_id": denied.Actor, "operation": operation, "required_actions": []string{operation}, "required_capabilities": []string{operation}})
	}
	if refused := renderRepositoryRefusal(cmd, cause); refused != nil {
		return refused
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	var structural *cli.InputError
	if errors.As(cause, &structural) {
		return writeFailure(cmd, jsonMode, operation, cause, cli.CodeInvalidArgument, structural.Error(), nil, structural.Details())
	}
	var conflict *journal.IdempotencyConflictError
	if errors.As(cause, &conflict) {
		return writeFailure(cmd, jsonMode, operation, cause, cli.CodeIdempotencyConflict, "idempotency key is bound to another request", nil, idempotencyConflictDetails(conflict))
	}
	return writeGenericFailure(cmd, jsonMode, operation, cause, cli.CodeInvalidArgument, "invalid Artifact verification request", nil, map[string]any{"argument": "input", "value": nil, "allowed": []string{"an existing Artifact ID"}})
}
