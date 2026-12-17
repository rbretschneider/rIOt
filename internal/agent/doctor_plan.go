package agent

import (
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// planDirUnaffected ends every warning about the records directory of the new
// actions. It says that Patch everything and Repair are not
// affected: they never open this directory (PATCH-DASH-001 AD-006).
const planDirUnaffected = "Patch everything and Repair are not affected"

// inspectPlanDir is the read-only check of the records directory; a test replaces it.
var inspectPlanDir = maintenance.InspectPlanDirectoryAt

// reportPlanRecords says what a read-only look at the directory of the records of
// the new actions found, with the helper's own tests (PATCH-DASH-001 S6-06). It
// claims only what it tested and creates and changes nothing.
func reportPlanRecords(path string) {
	rep := inspectPlanDir(path)
	switch rep.State {
	case maintenance.PlanDirUsable:
		pass("%s is usable: owner, rights and %d records checked", path, rep.Records)
	case maintenance.PlanDirMissing:
		warn("%s does not exist: Check now is refused on this host until install.sh is re-run as root. %s", path, planDirUnaffected)
	case maintenance.PlanDirInUse:
		warn("%s is in use: a file changed while it was read; run doctor again. %s", path, planDirUnaffected)
	case maintenance.PlanDirUnreadable:
		warn("%s cannot be read by this account (%s); run doctor as root. %s", path, rep.Detail, planDirUnaffected)
	default:
		warn("%s needs review by root, and Check now is refused until then: %s. %s", path, rep.Detail, planDirUnaffected)
	}
}
