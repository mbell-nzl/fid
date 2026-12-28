package epicrun

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicplan"
)

func TestPreApprovalPlanRequiresFullSequentialPlan(t *testing.T) {
	t.Parallel()
	p := epicplan.Plan{State: "todo", Validations: []epicplan.Validation{{ID: "V1", Claim: "Works", Verifier: "review:code"}}}
	if err := ValidatePlan(p); err == nil || !strings.Contains(err.Error(), "sequential epic") {
		t.Fatalf("pre-approval without full plan: %v", err)
	}
	p.Binding.Snapshot = &epicplan.Snapshot{Scheduling: "sequential"}
	if err := ValidatePlan(p); err != nil {
		t.Fatalf("valid plan: %v", err)
	}
}
