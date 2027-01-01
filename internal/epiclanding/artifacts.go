package epiclanding

import (
	"path/filepath"
	"strings"

	"github.com/mbell-nzl/fid/internal/artifactstore"
	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/config"
)

// kept checks the bytes of a counting receipt's declared evidence. The
// historical receipt stays immutable when an Artifact becomes unavailable.
func kept(root string, result *checkrecord.Result) (bool, error) {
	if result == nil || !result.Counts {
		return false, nil
	}
	if len(result.Artifacts) == 0 {
		return true, nil
	}
	ledger := config.LedgerDir(root)
	cfg, err := config.ReadProjectConfig(filepath.Join(ledger, config.ConfigFileName))
	if err != nil {
		return false, err
	}
	for _, a := range result.Artifacts {
		path := filepath.Join(ledger, cfg.ArtifactRoot, strings.TrimPrefix(a.Digest, "sha256:"))
		if err := artifactstore.Verify(path, a.Digest); err != nil {
			return false, nil
		}
	}
	return true, nil
}
