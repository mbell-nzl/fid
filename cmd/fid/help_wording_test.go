package main

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func TestHelpOneLineDescriptions(t *testing.T) {
	t.Parallel()

	var descriptions []struct{ name, text string }
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		// These commands' wording belongs to their own approved briefs.
		switch cmd.CommandPath() {
		case "fid approve", "fid waive", "fid epic", "fid help", "fid completion":
			return
		}
		descriptions = append(descriptions, struct{ name, text string }{cmd.CommandPath(), cmd.Short})
		for _, flags := range []*pflag.FlagSet{cmd.LocalNonPersistentFlags(), cmd.PersistentFlags()} {
			flags.VisitAll(func(flag *pflag.Flag) {
				descriptions = append(descriptions, struct{ name, text string }{cmd.CommandPath() + " --" + flag.Name, flag.Usage})
			})
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(newRootCommandAt(t.TempDir()))
	for _, description := range descriptions {
		t.Run(description.name, func(t *testing.T) {
			t.Parallel()
			text := description.text
			first, _ := utf8.DecodeRuneInString(text)
			if text == "" || text != strings.TrimSpace(text) || strings.ContainsAny(text, "\r\n") {
				t.Errorf("description must be one nonempty line: %q", text)
			}
			if !unicode.IsUpper(first) {
				t.Errorf("description must use sentence case: %q", text)
			}
			if strings.HasSuffix(text, ".") {
				t.Errorf("description must end without a full stop: %q", text)
			}
		})
	}
}

func TestHelpDataOutputsUnchanged(t *testing.T) {
	t.Parallel()

	// Digests observed before the wording change, including exact whitespace.
	for _, row := range []struct{ command, digest string }{
		{"artifact verify --example", "57ebd45724da35611d82451f1cb83db037b65fe6a62249d1146812933fd84d92"},
		{"review record --example", "77bde065f3bde920a1184baccc176f65f9b494485b6ee76760261eabdecaa0d5"},
		{"completion bash", "a0d6f435f244ad5c46c5d446899da4f9ecb5c24f61a1258ac4f739c7afe5afb1"},
		{"completion fish", "afdfd439adf4476230ce54726cf530451d5b2e540c5e7a398a1c29b6cc0a144c"},
		{"completion powershell", "7ec6f29b227699eb5a184f504ff7360a0e662113b86b09e16afb3932f0f3ec03"},
		{"completion zsh", "68a7e75696e0ad0503394ab14b7ed85a8f705bed4933b9e1373a064555057bcf"},
	} {
		t.Run(row.command, func(t *testing.T) {
			t.Parallel()
			result := executeCommandForTest(gittest.NewWorkspace(t), strings.Fields(row.command)...)
			if result.err != nil || result.stderr != "" {
				t.Fatalf("command failed: %#v", result)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(result.stdout))); got != row.digest {
				t.Fatalf("output SHA-256 = %s, want %s; output=%s", got, row.digest, result.stdout)
			}
		})
	}
}
