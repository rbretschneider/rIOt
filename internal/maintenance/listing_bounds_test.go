package maintenance

import "testing"

// TestRotate_PD_AC066_ListingBoundsAreTheNumbersOfTheADD covers S1-02: the other
// listing tests use the constants, so a changed constant would pass them. The ADD
// fixes the numbers: 256 names, batches of 256, 1,024 temp names.
func TestRotate_PD_AC066_ListingBoundsAreTheNumbersOfTheADD(t *testing.T) {
	if maxHistoryEntries != 256 || historyListBatch != 256 || maxTempNames != 1024 {
		t.Errorf("bounds are %d names, batches of %d, %d temp names; the ADD says 256, 256 and 1,024", maxHistoryEntries, historyListBatch, maxTempNames)
	}
}
