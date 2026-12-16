package maintenance

import (
	"bytes"
	"errors"
	"sort"
	"strconv"
	"strings"
)

// Security membership from the package lists of a recognised archive
// (PATCH-DASH-001 AD-003, SEC-012, SEC-013, SEC-021). Pure: the text arrives
// from `apt-get indextargets`, `/etc/os-release` and `apt-helper cat-file`.
//
// Nothing here decides what gets installed on its own. The index says which
// version of which package a recognised security archive offers; T only holds
// upgrades that Patch everything would also install, so a wrong label can at
// most put a package in the wrong list.

// Bounds of this file.
const (
	// MaxIndexTargetsBytes is the most output of `apt-get indextargets`.
	MaxIndexTargetsBytes = 1 << 20
	// MaxIndexTargets is the most stanzas of that output.
	MaxIndexTargets = 2000
	// MaxIndexBytes is the most bytes read from the lists of one run (AD-003).
	MaxIndexBytes = 256 << 20
	// MaxOSReleaseBytes is the most bytes read from os-release.
	MaxOSReleaseBytes = 16 << 10
	// MaxSourcesNamed is the most sources a result names.
	MaxSourcesNamed = 5
	// MaxSourceLabelBytes is the longest name of a source.
	MaxSourceLabelBytes = 128

	maxIndexLine        = 4096
	maxOffersPerPackage = 64
	listsDir            = "/var/lib/apt/lists"
)

// Texts of the key rule (AD-003).
const (
	KeyTextNotNamed = "signing key not named in the apt source"
	KeyTextNotKnown = "this apt version does not report signing keys"
	KeyTextForeign  = "signing key not named or not the distribution's"
)

// errIndexTooLarge is returned by the index reader at the byte limit.
var errIndexTooLarge = errors.New("the package lists are larger than the read limit")

func r13(format string, args ...any) *Refusal {
	return refuse(PlanRefuseSecurityUnknown, format, args...)
}

// osRelease is what the archive table needs from /etc/os-release.
type osRelease struct {
	ID, Codename string
}

// parseOSRelease reads ID and VERSION_CODENAME. Values may be quoted; anything
// that is not a plain lower-case token is refused, because the codename is
// compared against the archive.
func parseOSRelease(data string) (osRelease, error) {
	var o osRelease
	if len(data) > MaxOSReleaseBytes {
		return o, r13("os-release is larger than %d bytes", MaxOSReleaseBytes)
	}
	for text := data; text != ""; {
		line, rest, _ := strings.Cut(text, "\n")
		text = rest
		key, value, ok := strings.Cut(line, "=")
		if !ok || (key != "ID" && key != "VERSION_CODENAME") {
			continue
		}
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if !plainWord(value) {
			return osRelease{}, r13("os-release has an unreadable %s", key)
		}
		if key == "ID" {
			o.ID = value
		} else {
			o.Codename = value
		}
	}
	return o, nil
}

func plainWord(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' && c != '.' && c != '_' {
			return false
		}
	}
	return true
}

// archiveRow is a row of the closed table of OQ-01.
type archiveRow struct {
	Name            string
	Origin, Label   string
	Codename, Suite string
	keyringOK       func(string) bool
}

// archiveRowFor returns the security archive of a recognised system. Every other
// system, Raspbian and Ubuntu ESM included, has none (R13).
func archiveRowFor(o osRelease) (archiveRow, bool) {
	if o.Codename == "" {
		return archiveRow{}, false
	}
	switch o.ID {
	case "debian":
		return archiveRow{Name: "debian", Origin: "Debian", Label: "Debian-Security", Codename: o.Codename + "-security", keyringOK: debianKeyring}, true
	case "ubuntu":
		return archiveRow{Name: "ubuntu", Origin: "Ubuntu", Label: "Ubuntu", Suite: o.Codename + "-security", keyringOK: ubuntuKeyring}, true
	}
	return archiveRow{}, false
}

func debianKeyring(v string) bool {
	rest, ok := strings.CutPrefix(v, "/usr/share/keyrings/debian-archive-")
	if !ok {
		return false
	}
	for _, ext := range []string{".gpg", ".pgp", ".asc"} {
		if base, ok := strings.CutSuffix(rest, ext); ok && base != "" {
			for i := 0; i < len(base); i++ {
				c := base[i]
				if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '.' && c != '_' && c != '-' {
					return false
				}
			}
			return true
		}
	}
	return false
}

func ubuntuKeyring(v string) bool { return v == "/usr/share/keyrings/ubuntu-archive-keyring.gpg" }

// indexTarget is one stanza of `apt-get indextargets 'Created-By: Packages'`.
type indexTarget struct {
	Origin, Label, Suite, Codename string
	Site, Filename, CreatedBy      string
	SignedBy                       string
	HasSignedBy                    bool
}

// validListFile accepts a file directly inside /var/lib/apt/lists/ and nothing
// else, so `apt-helper cat-file` is never pointed outside it. The name may hold
// ":" and "%": apt writes a port with the first and an underscore of the path
// with the second (S8-06). Neither has a meaning as a path; "/" stays forbidden.
func validListFile(path string) bool {
	rest, ok := strings.CutPrefix(path, listsDir+"/")
	if !ok || rest == "" || len(rest) > 255 {
		return false
	}
	switch rest {
	case "lock", "partial", "auxfiles":
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') &&
			c != '_' && c != '.' && c != '+' && c != '~' && c != '-' && c != ':' && c != '%' {
			return false
		}
	}
	return !strings.HasPrefix(rest, ".")
}

// parseIndexTargets parses the stanzas of `apt-get indextargets`. A stanza with
// a repeated key, an unreadable line or no Filename refuses the whole output.
func parseIndexTargets(out PlanOutput) ([]indexTarget, error) {
	if !out.Succeeded() || len(out.Stdout) > MaxIndexTargetsBytes {
		return nil, r13("the index targets could not be read")
	}
	var targets []indexTarget
	var cur indexTarget
	seen := map[string]bool{}
	started := false
	lastKey := ""
	flush := func() error {
		if !started {
			return nil
		}
		started = false
		lastKey = ""
		clear(seen)
		if cur.Filename == "" {
			return r13("an index target has no file name")
		}
		if len(targets) >= MaxIndexTargets {
			return r13("more than %d index targets", MaxIndexTargets)
		}
		targets = append(targets, cur)
		cur = indexTarget{}
		return nil
	}
	for text := out.Stdout; text != ""; {
		line, rest, _ := strings.Cut(text, "\n")
		text = rest
		if line == "" {
			if err := flush(); err != nil {
				return nil, err
			}
			continue
		}
		if len(line) > maxIndexLine {
			return nil, r13("an index target line is too long")
		}
		// A line that starts with a space continues the field before it and never
		// starts a new one. apt prints such lines for a key that is embedded in a
		// source entry (apt 3) and for a label with a line break. The field then
		// holds a value that matches no archive row and no keyring; refusing the
		// whole output would let any third-party repository switch off Security
		// only (S8-05).
		if line[0] == ' ' {
			if lastKey == "" {
				return nil, r13("an index target line is unreadable")
			}
			cur.continueField(lastKey, line[1:])
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return nil, r13("an index target line is unreadable")
		}
		value = strings.TrimPrefix(value, " ")
		started = true
		if seen[key] {
			return nil, r13("an index target repeats %s", key)
		}
		seen[key] = true
		lastKey = key
		switch key {
		case "Origin":
			cur.Origin = value
		case "Label":
			cur.Label = value
		case "Suite":
			cur.Suite = value
		case "Codename":
			cur.Codename = value
		case "Site":
			cur.Site = value
		case "Filename":
			cur.Filename = value
		case "Created-By":
			cur.CreatedBy = value
		case "Signed-By":
			cur.SignedBy, cur.HasSignedBy = value, true
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return targets, nil
}

// continueField adds a continuation line to the field before it.
func (t *indexTarget) continueField(key, text string) {
	switch key {
	case "Origin":
		t.Origin += "\n" + text
	case "Label":
		t.Label += "\n" + text
	case "Suite":
		t.Suite += "\n" + text
	case "Codename":
		t.Codename += "\n" + text
	case "Site":
		t.Site += "\n" + text
	case "Filename":
		t.Filename += "\n" + text
	case "Created-By":
		t.CreatedBy += "\n" + text
	case "Signed-By":
		t.SignedBy += "\n" + text
	}
}

// matches compares every field the row names. A field the row leaves empty is
// not compared: Debian names the archive by Codename, Ubuntu by Suite. A row that
// does not name its archive by origin, label and one of codename and suite
// matches nothing: it would count every unlabelled repository (S8-07).
func (r archiveRow) matches(t indexTarget) bool {
	if r.Name == "" || r.Origin == "" || r.Label == "" || (r.Codename == "" && r.Suite == "") {
		return false
	}
	return t.CreatedBy == "Packages" && t.Origin == r.Origin && t.Label == r.Label &&
		(r.Codename == "" || t.Codename == r.Codename) && (r.Suite == "" || t.Suite == r.Suite)
}

// indexSelection is the outcome of the key rule.
type indexSelection struct {
	// Counted are the indexes whose packages count as security updates.
	Counted []indexTarget
	// Dropped matched the archive but are not counted. They are still read, only
	// to count what they would have offered.
	Dropped []indexTarget
	// AnyKeyReported is true when any stanza of the host names a key, a stanza that
	// is not an archive match included. apt 2.x never does (S-T3).
	AnyKeyReported bool
	// CountedWithoutKey is true when a counted index names no key.
	CountedWithoutKey bool
}

// selectSecurityIndexes applies the archive row and the key rule (AD-003):
//
//	Signed-By names exactly one of the distribution's own keyrings: proven, counts.
//	Signed-By names anything else: dropped.
//	Signed-By is missing: counts only if no matching stanza is proven.
//
// The step takes the system and not a row, so that an empty row cannot be passed
// (S8-07). "On this host" is read as "among the stanzas that match the archive": a
// host whose main archive names its key, and whose security entry does not, is
// a correct host (M8) and must not be refused. No match, a file outside the lists
// directory or an unreadable file name is R13.
func selectSecurityIndexes(osr osRelease, targets []indexTarget) (indexSelection, error) {
	var sel indexSelection
	row, known := archiveRowFor(osr)
	if !known {
		return sel, r13("this system has no recognised security archive")
	}
	var matching []indexTarget
	for _, t := range targets {
		if t.HasSignedBy {
			sel.AnyKeyReported = true
		}
		if row.matches(t) {
			if !validListFile(t.Filename) {
				return sel, r13("an index file lies outside %s", listsDir)
			}
			matching = append(matching, t)
		}
	}
	if len(matching) == 0 {
		return sel, r13("no package list belongs to the %s security archive", row.Name)
	}
	proven := false
	for _, t := range matching {
		if t.HasSignedBy && row.keyringOK(t.SignedBy) {
			proven = true
		}
	}
	for _, t := range matching {
		switch {
		case t.HasSignedBy && row.keyringOK(t.SignedBy):
			sel.Counted = append(sel.Counted, t)
		case t.HasSignedBy:
			sel.Dropped = append(sel.Dropped, t)
		case !proven:
			sel.Counted = append(sel.Counted, t)
			sel.CountedWithoutKey = true
		default:
			sel.Dropped = append(sel.Dropped, t)
		}
	}
	return sel, nil
}

// KeySentence says why a counted index has no named key, or "" if every counted
// index has one. aptVersion is the installed version of apt.
func (s indexSelection) KeySentence(aptVersion string, cmp func(a, b string) int) string {
	if !s.CountedWithoutKey {
		return ""
	}
	if !s.AnyKeyReported && aptVersion != "" && cmp(aptVersion, "3.0") < 0 {
		return KeyTextNotKnown
	}
	return KeyTextNotNamed
}

// sourceLabel names the site of an index for a result text. The site is text
// from the host's configuration: it is displayed and never used for a decision.
func sourceLabel(site string) string {
	const another = "another source"
	if rest, ok := strings.CutPrefix(site, "mirror+file:"); ok {
		if rest == "" || !printableASCII(rest) || len(rest) > MaxSourceLabelBytes-len("mirror list ") {
			return another
		}
		return "mirror list " + rest
	}
	host := site
	for _, scheme := range []string{"https://", "http://"} {
		if r, ok := strings.CutPrefix(host, scheme); ok {
			host = r
			break
		}
	}
	// apt reports the site with a path (http://deb.debian.org/debian-security):
	// only the authority is named. The path is cut first, so a "@" in it cannot
	// pass for the user part (S8-20).
	if slash := strings.IndexByte(host, '/'); slash >= 0 {
		host = host[:slash]
	}
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		host = host[at+1:]
	}
	name, port, hasPort := strings.Cut(host, ":")
	if name == "" || len(host) > MaxSourceLabelBytes || !hostLabel(name) || (hasPort && !digits(port)) {
		return another
	}
	return host
}

func hostLabel(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '.' && c != '-' {
			return false
		}
	}
	return s != ""
}

func digits(s string) bool {
	if s == "" || len(s) > 5 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// formatSources names the distinct sources of some indexes: at most five, then
// "and N more".
func formatSources(targets []indexTarget) string {
	var labels []string
	seen := map[string]bool{}
	for _, t := range targets {
		l := sourceLabel(t.Site)
		if !seen[l] {
			seen[l] = true
			labels = append(labels, l)
		}
	}
	if len(labels) > MaxSourcesNamed {
		more := len(labels) - MaxSourcesNamed
		return strings.Join(labels[:MaxSourcesNamed], ", ") + " and " + strconv.Itoa(more) + " more"
	}
	return strings.Join(labels, ", ")
}

// indexOffers holds, for installed package names only, the versions that a set
// of indexes offers.
type indexOffers struct {
	byName map[string][]indexOffer
	// pending counts the readers that were made for these offers and have not been
	// finished without a fault. A set with a pending reader is incomplete: it may
	// hold part of a list, and part of a list reads as "no security updates"
	// (S8-04).
	pending int
}

type indexOffer struct{ arch, version string }

// complete reports that every list that fed these offers was read to its end.
func (o *indexOffers) complete() bool { return o.pending == 0 }

// listBudget is the byte budget that all the lists of one run share (S8-09). A
// reader draws every byte from it, and when nothing is left it refuses.
type listBudget struct{ left int64 }

// newListBudget returns a budget of n bytes. n <= 0 is an empty budget.
func newListBudget(n int64) *listBudget { return &listBudget{left: max(n, 0)} }

func (b *listBudget) take(n int) bool {
	if b == nil || int64(n) > b.left {
		return false
	}
	b.left -= int64(n)
	return true
}

// newIndexOffers returns an empty set.
func newIndexOffers() *indexOffers { return &indexOffers{byName: map[string][]indexOffer{}} }

func (o *indexOffers) add(name, arch, version string) error {
	list := o.byName[name]
	for _, e := range list {
		if e.arch == arch && e.version == version {
			return nil
		}
	}
	if len(list) >= maxOffersPerPackage {
		return errors.New("too many versions of one package")
	}
	o.byName[name] = append(list, indexOffer{arch, version})
	return nil
}

// Has reports whether the index offers exactly this name, architecture and
// version.
func (o *indexOffers) Has(name, arch, version string) bool {
	for _, e := range o.byName[name] {
		if e.arch == arch && e.version == version {
			return true
		}
	}
	return false
}

// OffersHigher reports whether the index offers a higher version than installed
// for an installed instance of architecture arch. A build of the same
// architecture or an "all" build counts, and for an "all" instance any build.
func (o *indexOffers) OffersHigher(name, arch, installed string, cmp func(a, b string) int) bool {
	for _, e := range o.byName[name] {
		if (e.arch == arch || e.arch == "all" || arch == "all") && cmp(e.version, installed) > 0 {
			return true
		}
	}
	return false
}

// indexReader reads the output of `apt-helper cat-file LIST` while it is
// written, so a list of many megabytes is never held in memory. Only the fields
// Package, Version and Architecture are looked at, and only for installed
// package names. It is an io.Writer: a write error ends the command (SIGPIPE).
type indexReader struct {
	wanted map[string]bool
	offers *indexOffers
	budget *listBudget
	// tail holds the last two bytes written: a genuine list ends with a line end
	// and a blank line (M19).
	tail    [2]byte
	written int64
	line    []byte
	overrun bool
	stanza  struct {
		pkg, version, arch string
		fields             int
		have               [3]bool
	}
	stanzas int
	err     error
	done    bool
}

// newIndexReader returns a reader that collects the offers of the packages in
// wanted into offers. It takes every byte from budget, which all the lists of a
// run share. The offers stay incomplete until finish has succeeded.
func newIndexReader(wanted map[string]bool, offers *indexOffers, budget *listBudget) *indexReader {
	offers.pending++
	return &indexReader{wanted: wanted, offers: offers, budget: budget}
}

// Write implements io.Writer.
func (r *indexReader) Write(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if !r.budget.take(len(p)) {
		r.err = errIndexTooLarge
		return 0, r.err
	}
	if len(p) > 0 {
		if len(p) >= 2 {
			r.tail = [2]byte{p[len(p)-2], p[len(p)-1]}
		} else {
			r.tail = [2]byte{r.tail[1], p[0]}
		}
		r.written += int64(len(p))
	}
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			r.appendLine(p)
			break
		}
		r.appendLine(p[:i])
		if err := r.endLine(); err != nil {
			r.err = err
			return 0, err
		}
		p = p[i+1:]
	}
	return n, nil
}

func (r *indexReader) appendLine(b []byte) {
	if room := maxIndexLine - len(r.line); len(b) > room {
		b = b[:max(room, 0)]
		r.overrun = true
	}
	r.line = append(r.line, b...)
}

var (
	keyPackage = []byte("Package:")
	keyVersion = []byte("Version:")
	keyArch    = []byte("Architecture:")
)

func (r *indexReader) endLine() error {
	line, overrun := r.line, r.overrun
	r.line, r.overrun = r.line[:0], false
	if len(line) == 0 && !overrun {
		return r.endStanza()
	}
	if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
		return nil
	}
	colon := bytes.IndexByte(line, ':')
	if colon <= 0 {
		return errors.New("a line of a package list is not a field")
	}
	var slot int
	switch {
	case bytes.HasPrefix(line, keyPackage):
		slot = 0
	case bytes.HasPrefix(line, keyVersion):
		slot = 1
	case bytes.HasPrefix(line, keyArch):
		slot = 2
	default:
		r.stanza.fields++
		return nil
	}
	if overrun {
		return errors.New("a package list field is too long")
	}
	if r.stanza.have[slot] {
		return errors.New("a package list stanza repeats a field")
	}
	r.stanza.have[slot] = true
	r.stanza.fields++
	value := string(bytes.TrimSpace(line[colon+1:]))
	switch slot {
	case 0:
		r.stanza.pkg = value
	case 1:
		r.stanza.version = value
	default:
		r.stanza.arch = value
	}
	return nil
}

func (r *indexReader) endStanza() error {
	s := r.stanza
	r.stanza.pkg, r.stanza.version, r.stanza.arch = "", "", ""
	r.stanza.fields, r.stanza.have = 0, [3]bool{}
	if s.fields == 0 {
		return nil
	}
	if !s.have[0] || !s.have[1] || !s.have[2] {
		return errors.New("a package list stanza lacks Package, Version or Architecture")
	}
	r.stanzas++
	if !r.wanted[s.pkg] {
		return nil
	}
	if !ValidPackageName(s.pkg) || !ValidPackageVersion(s.version) || !ValidArch(s.arch) {
		return errors.New("a package list stanza of an installed package fails the grammar")
	}
	return r.offers.add(s.pkg, s.arch, s.version)
}

// finish ends the list and returns the first fault. out is how the command that
// printed it ended: a list counts only if it was read to its end (S8-04), so the
// command must have exited 0, in time and not interrupted (a cut .lz4 list makes
// apt-helper exit 100), and the text must end with a line end and a blank line
// (a cut .gz or plain list makes it exit 0 with half the text). A list without
// any package stanza proves nothing. Only a list that passed makes its offers
// complete.
func (r *indexReader) finish(out PlanOutput) error {
	if r.done {
		return nil
	}
	if r.err != nil {
		return r.err
	}
	fail := func(msg string) error {
		r.err = refuse(PlanRefuseSecurityUnknown, "%s", msg)
		return r.err
	}
	switch {
	case out.TimedOut:
		return fail("the command that read the package list ran out of time")
	case out.Interrupted:
		return fail("the command that read the package list was interrupted")
	case !out.Succeeded():
		return fail("the command that read the package list did not exit 0")
	case r.written < 2 || r.tail != [2]byte{'\n', '\n'}:
		return fail("the package list does not end with a line end and a blank line")
	}
	if len(r.line) > 0 || r.overrun {
		return fail("the package list ends inside a line")
	}
	if err := r.endStanza(); err != nil {
		r.err = err
		return err
	}
	if r.stanzas == 0 {
		return fail("the package list holds no package")
	}
	r.offers.pending--
	r.done = true
	r.err = errors.New("the package list reader is finished")
	return nil
}

// Stanzas is the number of package stanzas seen.
func (r *indexReader) Stanzas() int { return r.stanzas }

// LeftOut names an installed package for which an index offers a higher version
// and that the action did not install.
type LeftOut struct {
	Name   string
	Reason string
	Detail string
}

// Reasons of a left-out package, in the order a result names them.
const (
	LeftOutHeld      = "held"
	LeftOutKernelGPU = "kernel_gpu"
	LeftOutFamily    = "family"
	LeftOutUncounted = "uncounted_list"
	LeftOutOther     = "other"
)

// LeftOutSummary is what Security only did not install although a list offers it.
type LeftOutSummary struct {
	Items []LeftOut
	// ListsDropped is true when an index matched the archive but did not count.
	ListsDropped bool
	// made is set only by computeLeftOut, so only the result of a security target
	// can prove "none". A zero value, a summary of a selected target and the summary
	// of a nil target prove nothing (S8-13).
	made bool
}

// Count is the number of left-out packages.
func (s LeftOutSummary) Count() int { return len(s.Items) }

// NoneAvailableProven is the one case in which a result may say "No security
// updates are available": nothing was left out and no list was dropped (SEC-017).
func (s LeftOutSummary) NoneAvailableProven() bool { return s.made && len(s.Items) == 0 && !s.ListsDropped }

// computeLeftOut counts every installed package for which a counted or a dropped
// index offers a higher version than the installed one and which is not in T.
// why holds the reason a package was taken out of T, from the held, kernel/GPU
// and family rules; anything else counted is "other", and a package that only a
// dropped index offers is "uncounted_list".
func computeLeftOut(state *dpkgState, counted, dropped *indexOffers, droppedAny bool, inT map[string]bool, why map[string]LeftOut, cmp func(a, b string) int) LeftOutSummary {
	sum := LeftOutSummary{ListsDropped: droppedAny, made: true}
	seen := map[string]bool{}
	for _, p := range state.Installed() {
		if inT[p.Name+":"+p.Arch] || seen[p.Name] {
			continue
		}
		var item LeftOut
		switch {
		case counted.OffersHigher(p.Name, p.Arch, p.Version, cmp):
			item = LeftOut{Name: p.Name, Reason: LeftOutOther}
			if w, ok := why[p.Name]; ok {
				item = w
			}
		case dropped.OffersHigher(p.Name, p.Arch, p.Version, cmp):
			item = LeftOut{Name: p.Name, Reason: LeftOutUncounted}
		default:
			continue
		}
		seen[p.Name] = true
		sum.Items = append(sum.Items, item)
	}
	sort.Slice(sum.Items, func(i, j int) bool { return sum.Items[i].Name < sum.Items[j].Name })
	return sum
}
