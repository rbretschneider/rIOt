package diskhealth

import (
	"fmt"
	"strings"
)

const (
	missingSinceLayout     = "2006-01-02 15:04 UTC"
	combinedMissingJoiner  = "; "
	combinedMissingPattern = "%d drives missing on %s: %s"
)

// Message is the event text of a finding. Every message names the drive with
// DriveLabel (FR-018).
func Message(f Finding) string {
	drive := DriveLabel(f.Drive)
	switch f.Kind {
	case FindingSmartFailed:
		return fmt.Sprintf("Disk %s SMART health FAILED", drive)
	case FindingBadSectorsRose:
		return fmt.Sprintf("Disk %s bad sectors rose from %d to %d (+%d)", drive, f.OldTotal, f.NewTotal, f.Increase())
	case FindingMissing:
		return fmt.Sprintf("Disk %s is missing: not reported since %s", drive, sinceText(f))
	case FindingReturned:
		return fmt.Sprintf("Disk %s is back", drive)
	}
	return fmt.Sprintf("Disk %s: %s", drive, f.Kind)
}

func sinceText(f Finding) string {
	if f.Drive.MissingSince == nil {
		return "an unknown time"
	}
	return f.Drive.MissingSince.UTC().Format(missingSinceLayout)
}

// CombinedMissingMessage is the one event text for several missing drives that
// do not fit the notification cap (AD-013). It is capped at MaxCombinedMessageLen
// runes.
func CombinedMissingMessage(hostname string, missing []Finding) string {
	labels := make([]string, 0, len(missing))
	for _, f := range missing {
		labels = append(labels, DriveLabel(f.Drive))
	}
	msg := fmt.Sprintf(combinedMissingPattern, len(missing), hostname, strings.Join(labels, combinedMissingJoiner))
	return truncateRunes(msg, MaxCombinedMessageLen)
}
