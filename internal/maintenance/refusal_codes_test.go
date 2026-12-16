package maintenance

import (
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// The plan library keeps its own names for the refusal codes. The agent and the
// server know only the ones in models, so a code that differs would reach the
// dashboard as an unknown text.
func TestRefusals_PD_AC057_LibraryAndModelsUseTheSameCodes(t *testing.T) {
	for library, model := range map[string]string{
		PlanRefuseInvalidSelection: models.RefusedInvalidSelection,
		PlanRefuseNotUpgradable:    models.RefusedNotUpgradable,
		PlanRefuseHeldOrKernelGPU:  models.RefusedHeldOrRebootClass,
		PlanRefuseNeedsOthers:      models.RefusedNeedsOthers,
		PlanRefuseRemovalDowngrade: models.RefusedRemovalDowngrade,
		PlanRefuseSecurityUnknown:  models.RefusedSecurityUnknown,
		PlanRefuseStateBroken:      models.RefusedPackageStateBroke,
		PlanRefuseRefreshFailed:    models.RefusedRefreshFailed,
		PlanRefusePlanUnverified:   models.RefusedPlanUnverified,
		PlanRefuseIncompleteFamily: models.RefusedIncompleteFamily,
		PlanRefuseBusy:             models.RefusedBusy,
	} {
		if library != model {
			t.Errorf("[AC-057] the library says %q, models say %q", library, model)
		}
	}
}
