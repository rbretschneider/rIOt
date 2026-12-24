package diskhealth

import (
	"strings"
	"unicode"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Sanitize cleans an untrusted agent string before storage or use in a
// message (ADD AD-015): invalid UTF-8 and NULs are repaired, control, format
// and line/paragraph-separator characters are dropped, the result is trimmed
// and cut to at most maxRunes runes.
func Sanitize(s string, maxRunes int) string {
	cleaned := strings.Map(dropUnprintable, models.SanitizeText(s))
	return truncateRunes(strings.TrimSpace(cleaned), maxRunes)
}

// dropUnprintable removes runes in Unicode categories Cc, Cf, Zl and Zp.
func dropUnprintable(r rune) rune {
	if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
		return -1
	}
	return r
}

// truncateRunes cuts s to at most maxRunes runes without splitting a rune.
func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}
