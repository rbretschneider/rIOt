package maintenance

import (
	"strings"
)

// The directory rule of AD-004 (C34, S8-11): the plan library reads and fills the
// locations that the three locks and the lists guard, and it takes their names
// from apt's own configuration. A host that moves any of them (a second lists
// directory, the DietPi cache in /tmp, a status file elsewhere) would make the
// locks guard the wrong place, so the library compares the resolved paths of
// `apt-config dump` with the usual ones and refuses on any difference.

// MaxAptConfigBytes bounds the text of `apt-config dump`.
const MaxAptConfigBytes = 1 << 20

// maxAptConfigLines bounds the number of its lines.
const maxAptConfigLines = 20000

// aptDirRow is one row of the table: the name in apt's configuration, the path it
// must resolve to, and whether an empty value is allowed (apt then does not use
// the file at all).
type aptDirRow struct {
	name       string
	want       string
	emptyOK    bool
	fileInDir  string
	isFileName bool
}

// aptDirRows is the table of AD-004. The pkgcache and srcpkgcache files are the
// two that the DietPi setting empties; with a value they must lie directly in
// /var/cache/apt.
var aptDirRows = []aptDirRow{
	{name: "Dir::State::lists", want: "/var/lib/apt/lists"},
	{name: "Dir::State::status", want: "/var/lib/dpkg/status"},
	{name: "Dir::State::extended_states", want: "/var/lib/apt/extended_states"},
	{name: "Dir::Cache::archives", want: "/var/cache/apt/archives"},
	{name: "Dir::Cache::pkgcache", emptyOK: true, fileInDir: "/var/cache/apt", isFileName: true},
	{name: "Dir::Cache::srcpkgcache", emptyOK: true, fileInDir: "/var/cache/apt", isFileName: true},
	{name: "Dir::Etc::sourcelist", want: "/etc/apt/sources.list"},
	{name: "Dir::Etc::sourceparts", want: "/etc/apt/sources.list.d"},
	{name: "Dir::Etc::preferences", want: "/etc/apt/preferences"},
	{name: "Dir::Etc::preferencesparts", want: "/etc/apt/preferences.d"},
}

// aptDirParents are the names that the rows hang under. They have no row of their
// own (Dir::Cache is "/tmp/apt" on DietPi and the archives path is absolute), but
// none of them may be set under Binary:: either.
var aptDirParents = []string{"Dir", "Dir::State", "Dir::Cache", "Dir::Etc"}

// aptConfigFacts is what the library learns from the dump besides the verdict.
type aptConfigFacts struct {
	// DefaultReleaseSet is true when APT::Default-Release has a value. It is a pin
	// in effect: evidence 2 of the pin rule ("the host has no pins") fails.
	DefaultReleaseSet bool
	// DefaultReleaseScoped is true when it is set under Binary::, for a command
	// whose configuration the library does not read. The pin answer is then not known.
	DefaultReleaseScoped bool
}

// checkAptConfig parses the output of `apt-config dump` and checks the directory
// rule. It refuses (R16) on any unreadable line, any missing, repeated or empty
// name, any path that is not the usual one, and any of these names under Binary::.
func checkAptConfig(out PlanOutput) (aptConfigFacts, error) {
	var facts aptConfigFacts
	if !out.Succeeded() || out.StdoutCut || len(out.Stdout) > MaxAptConfigBytes {
		return facts, refuse(PlanRefusePlanUnverified, "the apt configuration could not be read")
	}
	if strings.ContainsAny(out.Stdout, "\r\x00") {
		return facts, refuse(PlanRefusePlanUnverified, "the apt configuration holds a control character")
	}
	values := map[string]string{}
	lines := strings.Split(strings.TrimSuffix(out.Stdout, "\n"), "\n")
	if len(lines) > maxAptConfigLines {
		return facts, refuse(PlanRefusePlanUnverified, "the apt configuration has more than %d lines", maxAptConfigLines)
	}
	for _, line := range lines {
		name, value, ok := splitConfigLine(line)
		if !ok {
			return facts, refuse(PlanRefusePlanUnverified, "an unreadable line in the apt configuration")
		}
		key := strings.ToLower(name)
		if scoped, rest := binaryScoped(key); scoped {
			if refusesUnderBinary(rest) {
				return facts, refuse(PlanRefusePlanUnverified, "the apt configuration sets %s for one command", name)
			}
			if rest == "apt::default-release" && value != "" {
				facts.DefaultReleaseScoped = true
			}
			continue
		}
		if key == "rootdir" && value != "" && value != "/" {
			return facts, refuse(PlanRefusePlanUnverified, "the apt configuration moves the root directory")
		}
		if key == "apt::default-release" && value != "" {
			facts.DefaultReleaseSet = true
		}
		if isDirName(key) {
			if strings.Contains(value, "\\") {
				return facts, refuse(PlanRefusePlanUnverified, "%s holds a backslash", name)
			}
			if _, dup := values[key]; dup {
				return facts, refuse(PlanRefusePlanUnverified, "the apt configuration names %s twice", name)
			}
			values[key] = value
		}
	}
	for _, p := range aptDirParents {
		if _, ok := values[strings.ToLower(p)]; !ok {
			return facts, refuse(PlanRefusePlanUnverified, "the apt configuration has no %s", p)
		}
	}
	if values["dir"] != "/" {
		return facts, refuse(PlanRefusePlanUnverified, "Dir of the apt configuration is not /")
	}
	for _, row := range aptDirRows {
		raw, ok := values[strings.ToLower(row.name)]
		if !ok {
			return facts, refuse(PlanRefusePlanUnverified, "the apt configuration has no %s", row.name)
		}
		if raw == "" {
			if !row.emptyOK {
				return facts, refuse(PlanRefusePlanUnverified, "%s is empty in the apt configuration", row.name)
			}
			continue
		}
		got, ok := resolveAptPath(values, strings.ToLower(row.name))
		if !ok {
			return facts, refuse(PlanRefusePlanUnverified, "%s cannot be resolved", row.name)
		}
		if row.isFileName {
			dir, base := splitLast(got)
			if dir != row.fileInDir || base == "" {
				return facts, refuse(PlanRefusePlanUnverified, "%s is not a file in %s but %s", row.name, row.fileInDir, got)
			}
			continue
		}
		if got != row.want {
			return facts, refuse(PlanRefusePlanUnverified, "%s resolves to %s, not %s", row.name, got, row.want)
		}
	}
	return facts, nil
}

// splitConfigLine splits `Name "value";`. The name is the usual apt name grammar;
// the value holds no quote and no backslash (apt never prints either for the
// names that matter, and a value with one is not read).
func splitConfigLine(line string) (name, value string, ok bool) {
	i := strings.IndexByte(line, ' ')
	if i <= 0 || !strings.HasSuffix(line, "\";") || len(line) < i+4 || line[i+1] != '"' {
		return "", "", false
	}
	name = line[:i]
	for j := 0; j < len(name); j++ {
		c := name[j]
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') &&
			c != ':' && c != '_' && c != '-' && c != '.' && c != '/' && c != '+' {
			return "", "", false
		}
	}
	value = line[i+2 : len(line)-2]
	if strings.Contains(value, "\"") {
		return "", "", false
	}
	return name, value, true
}

// binaryScoped splits "binary::<program>::rest" (lower case).
func binaryScoped(key string) (bool, string) {
	rest, ok := strings.CutPrefix(key, "binary::")
	if !ok {
		return false, ""
	}
	_, after, ok := strings.Cut(rest, "::")
	if !ok {
		return true, ""
	}
	return true, after
}

// refusesUnderBinary is true for any name below Binary::<program>:: that the
// directory rule is about: Dir itself or anything under it, and RootDir.
func refusesUnderBinary(rest string) bool {
	return rest == "dir" || strings.HasPrefix(rest, "dir::") || rest == "rootdir"
}

// isDirName is true for the names the rule needs: the parents and every row.
func isDirName(key string) bool {
	for _, p := range aptDirParents {
		if key == strings.ToLower(p) {
			return true
		}
	}
	for _, r := range aptDirRows {
		if key == strings.ToLower(r.name) {
			return true
		}
	}
	return false
}

// resolveAptPath resolves a name as apt's FindFile does: an absolute value stands;
// a relative one is placed behind the resolved value of its parent, and a parent
// with an empty value is skipped and the next one up is used. Dir has no parent.
// The result has no trailing slash, and a path with ".", "..", "~", an empty
// segment or a relative start is not accepted.
func resolveAptPath(values map[string]string, key string) (string, bool) {
	v := values[key]
	if strings.HasPrefix(v, "/") {
		return cleanAptPath(v)
	}
	parent := key
	for {
		i := strings.LastIndex(parent, "::")
		if i < 0 {
			return "", false
		}
		parent = parent[:i]
		pv, ok := values[parent]
		if !ok {
			return "", false
		}
		if pv == "" {
			continue
		}
		base, ok := resolveAptPath(values, parent)
		if !ok {
			return "", false
		}
		return cleanAptPath(strings.TrimSuffix(base, "/") + "/" + v)
	}
}

// cleanAptPath accepts an absolute path made of plain segments. One trailing
// slash is ignored; nothing else is normalised.
func cleanAptPath(p string) (string, bool) {
	if !strings.HasPrefix(p, "/") {
		return "", false
	}
	trimmed := strings.TrimSuffix(p, "/")
	if trimmed == "" {
		return "/", true
	}
	for _, seg := range strings.Split(trimmed[1:], "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "~") {
			return "", false
		}
	}
	return trimmed, true
}

func splitLast(p string) (dir, base string) {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return "", p
	}
	if i == 0 {
		return "/", p[1:]
	}
	return p[:i], p[i+1:]
}
