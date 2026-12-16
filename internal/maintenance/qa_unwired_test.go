package maintenance

import (
	"testing"

	"github.com/google/uuid"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8). The slice must not make the
// helper accept a request version it did not accept before. A version 3 to 5
// request that carries an extra-updater list would pass the second half of the
// check alone, so it has to be tried with the list.
// Covers S8-unwired
func TestUnwired_PD_S8_QA_NewRequestVersionIsRefusedEvenWithAnUpdaterList(t *testing.T) {
	id := uuid.NewString()
	for _, version := range []int{0, 3, 4, 5, 6, 100, -1} {
		for _, mode := range []string{"full", "security", "repair"} {
			r := Request{Version: version, CommandID: id, Mode: mode, ExtraUpdaters: []string{"dietpi"}}
			if err := ValidateRequest(r); err == nil {
				t.Errorf("[S8] version %d, mode %s with an updater list was accepted", version, mode)
			}
		}
	}
}
