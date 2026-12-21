package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestRootCommandsHaveHelpGroups(t *testing.T) {
	t.Parallel()

	cmd := newRootCommandAt(t.TempDir())
	for _, child := range cmd.Commands() {
		if !child.IsAvailableCommand() || child.Name() == "help" || child.Name() == "completion" {
			continue
		}
		if child.GroupID == "" {
			t.Errorf("available top-level command %q has no help group", child.Name())
		}
	}
}

func TestRootHelpGroups(t *testing.T) {
	t.Parallel()

	groups := []struct {
		heading  string
		commands []string
	}{
		{"See where things stand:", []string{"activity", "artifact", "journal", "show", "sql", "status"}},
		{"Plan work:", []string{"issue", "label", "link"}},
		{"Work a task (agents and the loop):", []string{"check", "done", "handoff", "heartbeat", "merge", "next", "park", "review", "start", "usage"}},
		{"Decide as a person:", []string{"accept", "answer", "approve", "epic", "finding", "hold", "rework", "takeover", "waive"}},
		{"Look after the ledger:", []string{"backup", "export", "init", "maintenance", "rebuild", "restore"}},
		{"Additional Commands:", []string{"completion", "help"}},
	}
	for _, args := range [][]string{{"--help"}, {"help"}, {}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("root help: %v", err)
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
			help := stdout.String()
			if !strings.HasPrefix(help, cmd.Long+"\n\n") {
				t.Errorf("root help lacks description: %s", help)
			}
			lastHeading := -1
			for _, group := range groups {
				position := strings.Index(help, "\n"+group.heading+"\n")
				if position == -1 || position <= lastHeading {
					t.Fatalf("heading %q missing or out of order in root help:\n%s", group.heading, help)
				}
				lastHeading = position
				section := strings.SplitN(help[position+len(group.heading)+2:], "\n\n", 2)[0]
				var names []string
				for _, line := range strings.Split(section, "\n") {
					if fields := strings.Fields(line); len(fields) != 0 {
						names = append(names, fields[0])
					}
				}
				if !slices.Equal(names, group.commands) {
					t.Errorf("%s commands = %v, want %v", group.heading, names, group.commands)
				}
			}
		})
	}
}

func TestRootDescription(t *testing.T) {
	t.Parallel()

	cmd := newRootCommandAt(t.TempDir())
	for _, description := range []struct {
		name string
		got  string
		want string
	}{
		{"Short", cmd.Short, "Track local-first work with receipts for agent-written code"},
		{"Long", cmd.Long, "fid is a local-first work ledger with receipts for agent-written code.\n\nStart with `fid status`: what needs you, recent merges, work in progress and what's ready."},
	} {
		if description.got != description.want {
			t.Errorf("%s = %q, want %q", description.name, description.got, description.want)
		}
	}
}
