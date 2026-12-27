package status

import (
	"github.com/mbell-nzl/fid/internal/mergerecord"
)

func (result *Result) addAutomaticStop(q mergerecord.Reader) error {
	stop, err := mergerecord.ActiveStop(q)
	if err != nil {
		return err
	}
	if stop != "" {
		action := `fid merge clear --actor human:mark --reason "<why automatic merges may resume>"`
		result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "automatic-merges-stopped", Summary: "Automatic merges stopped: failed CI on an automatic or unclear merge (" + stop + ")", NextAction: &action})
	}
	return nil
}
