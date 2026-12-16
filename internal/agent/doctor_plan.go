package agent

import (
	"errors"
	"os"
)

// reportPlanRecords says whether the directory of the records of the new actions
// exists, which root's installer creates (PATCH-DASH-001 AD-006). It only looks:
// nothing is created or changed. Without it Check now is refused by the helper,
// and Patch everything and Repair are not
// affected in any way.
func reportPlanRecords(path string) {
	st, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		warn("%s does not exist: Check now is refused on this host until install.sh is re-run as root. Patch everything and Repair are not affected", path)
	case err != nil:
		warn("cannot look at %s as this account (%v)", path, err)
	case !st.IsDir():
		warn("%s is not a directory: Check now is refused on this host. Ask root to look at it", path)
	default:
		pass("%s exists (root-owned; only root writes it)", path)
	}
}
