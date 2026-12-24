package diskhealth

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Label validation errors; the handler returns their text with a 400.
var (
	ErrLabelTooLong      = fmt.Errorf("label must be at most %d characters", MaxLabelLen)
	ErrLabelNotPrintable = errors.New("label must contain printable characters only")
)

// ValidateLabel trims an operator label and checks it: at most MaxLabelLen
// runes, every rune printable. The empty string is valid and clears the label.
func ValidateLabel(raw string) (string, error) {
	label := strings.TrimSpace(raw)
	if utf8.RuneCountInString(label) > MaxLabelLen {
		return "", ErrLabelTooLong
	}
	for _, r := range label {
		if !unicode.IsPrint(r) {
			return "", ErrLabelNotPrintable
		}
	}
	return label, nil
}

// DriveLabel names a drive in every drive message (FR-018):
//
//	<label> (serial <S>, <model>, <name>)   when labelled
//	serial <S> (<model>, <name>)            otherwise
//
// Empty model or name are left out. A drive without a serial falls back to
// "<name> (<model>)", the pre-registry format.
func DriveLabel(e models.DiskDriveRegistryEntry) string {
	if e.Serial == "" {
		return nameAndModel(e)
	}
	details := joinNonEmpty(e.Model, e.LastName)
	if e.Label != "" {
		return e.Label + " (" + joinNonEmpty("serial "+e.Serial, details) + ")"
	}
	if details == "" {
		return "serial " + e.Serial
	}
	return "serial " + e.Serial + " (" + details + ")"
}

func nameAndModel(e models.DiskDriveRegistryEntry) string {
	if e.Model == "" {
		return e.LastName
	}
	return e.LastName + " (" + e.Model + ")"
}

func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, ", ")
}
