package trustpath

import (
	"fmt"
	"regexp"
	"strings"
)

// macOS access list text, as printed by `ls -lde` (SEC-007). The first line is
// the file itself and is ignored whatever its flag character is ('+' or '@');
// every following line must be an entry of the known form.
var aclLine = regexp.MustCompile(`^\s*\d+: (user|group|[a-z]+):\S.*? (?:inherited )?(allow|deny) ([a-z_,]+)$`)

var writeLike = map[string]bool{
	"write": true, "append": true, "add_file": true, "add_subdirectory": true,
	"delete": true, "delete_child": true, "writeattr": true, "writeextattr": true,
	"writesecurity": true, "chown": true,
}

var harmless = map[string]bool{
	"read": true, "list": true, "search": true, "execute": true, "readattr": true,
	"readextattr": true, "readsecurity": true, "file_inherit": true,
	"directory_inherit": true, "limit_inherit": true, "only_inherit": true,
}

// ParseACL reads the output of `ls -lde`. It returns an error for an entry that
// grants a write-like right or an unknown right, and for any line that does not
// match the known form. Deny entries are read but never make a folder safe.
func ParseACL(output string) error {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := aclLine.FindStringSubmatch(line)
		if m == nil {
			return fmt.Errorf("unknown access list line %q", strings.TrimSpace(line))
		}
		if m[2] == "deny" {
			continue
		}
		for _, right := range strings.Split(m[3], ",") {
			switch {
			case writeLike[right]:
				return fmt.Errorf("an access list entry allows %s", right)
			case !harmless[right]:
				return fmt.Errorf("an access list entry has the unknown right %q", right)
			}
		}
	}
	return nil
}
