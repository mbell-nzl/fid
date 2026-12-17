//go:build integration

package integration

import (
	"slices"
	"testing"
)

func TestP23HelpCommandNames(t *testing.T) {
	t.Parallel()

	for _, fixture := range []struct {
		name string
		help string
		want []string
	}{
		{
			name: "ungrouped",
			help: "Usage:\n  fid [command]\n\nAvailable Commands:\n  help    Help about any command\n  issue   Manage issues\n  status  Show status\n\nFlags:\n  -h, --help  help for fid\n",
			want: []string{"issue", "status"},
		},
		{
			name: "grouped",
			help: "Usage:\n  fid [command]\n\nSee where things stand:\n  status  Show status\n\nPlan work:\n  issue   Manage issues\n\nAdditional Commands:\n  completion  Generate a completion script\n  help        Help about any command\n\nFlags:\n  -h, --help  help for fid\n",
			want: []string{"status", "issue", "completion"},
		},
		{
			name: "leaf with examples",
			help: "Usage:\n  status [flags]\n\nAliases:\n  status, summary\n\nExamples:\n  fid status\n\nFlags:\n  -h, --help  help for status\n\nGlobal Flags:\n  --json  emit JSON\n",
			want: nil,
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			t.Parallel()
			if got := p23HelpCommandNames(fixture.help); !slices.Equal(got, fixture.want) {
				t.Errorf("command names = %v, want %v", got, fixture.want)
			}
		})
	}
}
