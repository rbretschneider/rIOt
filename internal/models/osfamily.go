package models

import "strings"

// Operating system families shown on the Devices page.
const (
	OSFamilyLinux   = "linux"
	OSFamilyWindows = "windows"
	OSFamilyMacOS   = "macos"

	maxOSNameLen = 128
)

// Family maps the reported OS to a family, or "" when it is missing or is not
// one of the three. Agents report a distribution ID on Linux ("debian"),
// "darwin" on macOS and the full product name on Windows ("Microsoft Windows 11
// Pro").
func (o *OSInfo) Family() string {
	if o == nil {
		return ""
	}
	id := strings.ToLower(strings.TrimSpace(o.ID))
	if id == "" {
		id = strings.ToLower(strings.TrimSpace(o.Name))
	}
	switch {
	case id == "":
		return ""
	case strings.Contains(id, "windows"):
		return OSFamilyWindows
	case strings.HasPrefix(id, "darwin"), strings.HasPrefix(id, "macos"), strings.HasPrefix(id, "mac os"):
		return OSFamilyMacOS
	case strings.Contains(id, "bsd"), strings.HasPrefix(id, "solaris"), strings.HasPrefix(id, "illumos"), strings.HasPrefix(id, "aix"):
		return ""
	default:
		return OSFamilyLinux
	}
}

// DisplayName is the reported name as bounded plain text. The agent is not
// trusted to send a short or clean string.
func (o *OSInfo) DisplayName() string {
	if o == nil {
		return ""
	}
	return TruncateHead(SanitizeText(strings.TrimSpace(o.Name)), maxOSNameLen)
}
