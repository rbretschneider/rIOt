package updatesview

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/redact"
)

// Item types (ADD 6.1).
const (
	TypePackage   = "package"
	TypeReboot    = "reboot"
	TypeRelease   = "release"
	TypeExtra     = "extra"
	TypeContainer = "container"
	TypeAgent     = "agent"
)

// Security flag values of an item.
const (
	SecurityYes     = "yes"
	SecurityNo      = "no"
	SecurityUnknown = "unknown"
)

// Reasons a package row cannot be ticked (ADD 6.1). The kernel family reason is
// added with the family table of slice 8.
const (
	NotSelectableHeld        = "held"
	NotSelectableRebootClass = "reboot_class"
	NotSelectableListsStale  = "lists_stale"
	NotSelectableInvalidName = "invalid_name"
)

// MaxOutdatedContainers is how many outdated containers one host lists. The
// rest are counted in one summary item, so totals stay right.
const MaxOutdatedContainers = 200

// packageNamePattern is the package name grammar of FRD Section 7. A listed name
// outside it can be shown but never ticked.
var packageNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,127}$`)

// Item is one outdated thing on one host (ADD 6.1). Count and SecurityCount are
// what the dashboard sums, for the package tile and the table alike, so the two
// cannot disagree (AD-009).
type Item struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	Name           string `json:"name"`
	Installed      string `json:"installed,omitempty"`
	Available      string `json:"available,omitempty"`
	Source         string `json:"source,omitempty"`
	Security       string `json:"security"`
	Class          string `json:"class,omitempty"`
	Held           bool   `json:"held"`
	Summary        bool   `json:"summary"`
	ListsOutOfDate bool   `json:"lists_out_of_date"`
	Selectable     bool   `json:"selectable"`
	NotSelectable  string `json:"not_selectable_reason,omitempty"`
	Count          int    `json:"count"`
	SecurityCount  int    `json:"security_count"`
}

// Host is one device with its state, ages, actions and items (ADD 6.1).
type Host struct {
	DeviceID            string     `json:"device_id"`
	Hostname            string     `json:"hostname"`
	Status              string     `json:"status"`
	OSFamily            string     `json:"os_family"`
	OSName              string     `json:"os_name"`
	Platform            string     `json:"platform,omitempty"`
	PackageState        string     `json:"package_state"`
	Reasons             []string   `json:"reasons"`
	UpToDate            bool       `json:"up_to_date"`
	UpdatesAt           *time.Time `json:"updates_at"`
	ListsRefreshedAt    *time.Time `json:"lists_refreshed_at"`
	PackageManager      string     `json:"package_manager"`
	AutoPatch           bool       `json:"auto_patch"`
	RepairSuggested     bool       `json:"repair_suggested"`
	ContainersUnchecked int        `json:"containers_unchecked"`
	Actions             Actions    `json:"actions"`
	Items               []Item     `json:"items"`
}

// Response is the body of GET /api/v1/fleet/updates.
type Response struct {
	GeneratedAt time.Time `json:"generated_at"`
	Hosts       []Host    `json:"hosts"`
}

// Container is one outdated container, as the query projects it.
type Container struct {
	ID    string
	Name  string
	Image string
}

// Containers is what the query reports about the containers of one host:
// the outdated ones (at most MaxOutdatedContainers), how many there are in
// all, and how many running containers could not be checked.
type Containers struct {
	Outdated      []Container
	OutdatedTotal int
	Unchecked     int
}

// RunFact is the newest finished os_update that counts for repair_suggested.
type RunFact struct {
	Mode   string
	Status string
	Step   string
}

// HostInput is everything about one host the answer is built from.
type HostInput struct {
	DeviceID     string
	Hostname     string
	Status       string
	OSFamily     string
	OSName       string
	AgentVersion string
	// AutoPatch is the device's own flag.
	AutoPatch bool
	// UpdatesAt is when Updates was reported; nil with Updates nil.
	UpdatesAt *time.Time
	// Updates is the newest stored updates section, nil when none is stored.
	Updates    *models.UpdateInfo
	Containers Containers
	// Run is the newest finished os_update that counts, nil when there is none.
	Run *RunFact
	// LastCheckAt is the newest Check now inside CheckInterval, nil when none.
	LastCheckAt *time.Time
}

// Options holds what is the same for every host of one answer.
type Options struct {
	// AutoPatchOn is true when the server's automatic OS patching is not disabled.
	AutoPatchOn bool
	// LatestAgent reports the newest released agent version a host with this
	// version could update to, and false when there is none or it is not known.
	// nil means no agent items.
	LatestAgent func(agentVersion string) (latest string, newer bool)
	// PackageRowBudget and ContainerBudget replace MaxResponsePackageRows and
	// MaxResponseContainers when above zero. Tests use them to reach the cut
	// with a few rows.
	PackageRowBudget int
	ContainerBudget  int
}

// Size bounds of one answer, over all hosts together (PATCH-DASH-001 AD-009,
// Section 11). Hosts are served in the order given until a budget is used up;
// the rows left over fold into the "N more" summaries, so no total is lost.
const (
	// MaxResponsePackageRows is how many package rows one answer lists.
	MaxResponsePackageRows = 20000
	// MaxResponseContainers is how many outdated containers one answer lists.
	MaxResponseContainers = 5000
)

// budget is what is left of the size bounds while an answer is built.
type budget struct {
	packages   int
	containers int
}

// Build builds the answer for the hosts, in the order given.
func Build(now time.Time, hosts []HostInput, opts Options) Response {
	left := budget{packages: MaxResponsePackageRows, containers: MaxResponseContainers}
	if opts.PackageRowBudget > 0 {
		left.packages = opts.PackageRowBudget
	}
	if opts.ContainerBudget > 0 {
		left.containers = opts.ContainerBudget
	}
	out := Response{GeneratedAt: now.UTC(), Hosts: make([]Host, 0, len(hosts))}
	for _, in := range hosts {
		out.Hosts = append(out.Hosts, buildHost(now, in, opts, &left))
	}
	return out
}

func buildHost(now time.Time, in HostInput, opts Options, left *budget) Host {
	// A report without a time is no report: its age cannot be told.
	stateIn := StateInput{OSFamily: in.OSFamily}
	if in.UpdatesAt != nil {
		stateIn.Report, stateIn.ReportAt = in.Updates, *in.UpdatesAt
	}
	state := ComputeState(stateIn, now)

	host := Host{
		DeviceID:            in.DeviceID,
		Hostname:            models.CleanUpdateText(in.Hostname),
		Status:              in.Status,
		OSFamily:            in.OSFamily,
		OSName:              models.CleanUpdateText(in.OSName),
		PackageState:        string(state.Package),
		Reasons:             make([]string, 0, len(state.Reasons)),
		UpdatesAt:           in.UpdatesAt,
		AutoPatch:           in.AutoPatch && opts.AutoPatchOn,
		ContainersUnchecked: in.Containers.Unchecked,
		Items:               []Item{},
	}
	for _, r := range state.Reasons {
		host.Reasons = append(host.Reasons, string(r))
	}

	report := stateIn.Report
	if report != nil {
		host.PackageManager = report.PackageManager
		host.Platform = report.Platform
		host.ListsRefreshedAt = report.LastCheckTime
	}
	host.Actions = ComputeActions(ActionInputFor(in), now)
	host.RepairSuggested = repairSuggested(in.Run, host.PackageManager)

	if state.Package != StateNotSupported && report != nil {
		host.Items = append(host.Items, packageItems(report, state, left)...)
		host.Items = append(host.Items, reportItems(report)...)
	}
	host.Items = append(host.Items, containerItems(in.Containers, left)...)
	if opts.LatestAgent != nil && in.AgentVersion != "" {
		if latest, newer := opts.LatestAgent(in.AgentVersion); newer {
			host.Items = append(host.Items, Item{
				ID: "agent", Type: TypeAgent, Name: "rIOt agent",
				Installed: models.CleanUpdateText(in.AgentVersion), Available: models.CleanUpdateText(latest),
				Security: SecurityNo, Count: 1,
			})
		}
	}
	host.UpToDate = state.Package == StateKnown && len(host.Items) == 0
	return host
}

// repairSuggested says whether "Repair package state" is offered: apt hosts
// only, when the newest finished run failed or timed out, or a run of a new
// mode was refused because the package state is broken (ADD 6.1). The query
// already skipped the other refused runs of the new modes. A refusal step from
// a run of an existing mode means nothing, so it is not read.
func repairSuggested(run *RunFact, packageManager string) bool {
	if run == nil || packageManager != "apt" {
		return false
	}
	switch models.CommandState(run.Status) {
	case models.CommandFailed, models.CommandTimedOut:
		return true
	}
	newMode := run.Mode == models.OSUpdateModeSecurityOnly || run.Mode == models.OSUpdateModeSelected
	return newMode && run.Step == "refused_package_state_broken"
}

// packageItems lists the pending OS packages and the summaries that make the
// totals right (AD-009 counting table, FR-019, FR-020).
func packageItems(report *models.UpdateInfo, state State, left *budget) []Item {
	stale := hasReason(state, ReasonListsStale)
	held := heldSet(report)
	total := report.PendingUpdates
	if total < len(report.Updates) {
		total = len(report.Updates)
	}

	var items []Item
	seen := map[string]int{}
	listed, listedSecurity := 0, 0
	for _, row := range report.Updates {
		security := rowSecurity(row)
		if stale && security != SecurityYes {
			// A host with stale lists must not list its non-security packages
			// (FR-019): they may no longer be pending.
			continue
		}
		if left.packages == 0 {
			// The answer is full. The row is not lost: it stays in the totals
			// that the summaries below carry.
			break
		}
		left.packages--
		listed++
		it := Item{
			ID:             packageID(row.Name, seen),
			Type:           TypePackage,
			Name:           row.Name,
			Installed:      row.CurrentVer,
			Available:      row.NewVer,
			Source:         row.Source,
			Security:       security,
			Class:          rowClass(row),
			Held:           held[row.Name],
			ListsOutOfDate: stale,
			Count:          1,
		}
		if security == SecurityYes {
			it.SecurityCount = 1
			listedSecurity++
		}
		it.Selectable, it.NotSelectable = selectability(it, report.PackageManager, stale)
		items = append(items, it)
	}

	if !stale {
		if more := total - listed; more > 0 {
			items = append(items, Item{
				ID: "summary:more", Type: TypePackage, Summary: true,
				Name:     fmt.Sprintf("%d more packages", more),
				Security: SecurityUnknown, Count: more,
			})
		}
	}
	// Security updates the agent counted but did not name. Rows with an unknown
	// flag stay in the package count; the security count comes from the total.
	if undisclosed := report.PendingSecurityCount - listedSecurity; undisclosed > 0 {
		it := Item{
			ID: "summary:security", Type: TypePackage, Summary: true,
			Name:          fmt.Sprintf("%d security updates; this agent does not say which", undisclosed),
			Security:      SecurityYes,
			SecurityCount: undisclosed,
		}
		if stale {
			// Stale lists keep only the security packages in the package count too.
			it.Count = undisclosed
		}
		items = append(items, it)
	}
	return items
}

// reportItems are the items of a report that are not packages: a reboot, a
// release upgrade and the extra updaters with an update waiting.
func reportItems(report *models.UpdateInfo) []Item {
	var items []Item
	if report.RebootRequired {
		items = append(items, Item{ID: "reboot", Type: TypeReboot, Name: "Reboot required", Security: SecurityNo, Count: 1})
	}
	if ru := report.ReleaseUpgrade; ru != nil && ru.Status == models.FactStatusAvailable {
		name := models.CleanUpdateText(ru.Name)
		display := name
		if display == "" {
			display = "OS release upgrade"
		}
		items = append(items, Item{ID: "release", Type: TypeRelease, Name: display, Available: name, Security: SecurityNo, Count: 1})
	}
	for _, e := range report.ExtraUpdaters {
		if !e.Pending() {
			continue
		}
		items = append(items, Item{
			ID: "extra:" + e.ID, Type: TypeExtra, Name: e.ID,
			Installed: e.InstalledVersion, Available: e.AvailableVersion,
			Security: SecurityNo, Count: 1,
		})
	}
	return items
}

// containerItems lists the outdated containers; the image is masked like in
// the containers endpoint. Containers beyond the cap are one summary item.
func containerItems(c Containers, left *budget) []Item {
	var items []Item
	seen := map[string]int{}
	for _, ct := range c.Outdated {
		if left.containers == 0 {
			break
		}
		left.containers--
		name := models.CleanUpdateText(strings.TrimLeft(ct.Name, "/"))
		image, _ := redact.MaskLine(models.CleanUpdateText(ct.Image))
		id := models.CleanUpdateText(ct.ID)
		if id == "" {
			id = name
		}
		items = append(items, Item{
			ID: packageIDWithPrefix("container:", id, seen), Type: TypeContainer, Name: name,
			Source: image, Security: SecurityNo, Count: 1,
		})
	}
	if more := c.OutdatedTotal - len(items); more > 0 {
		items = append(items, Item{
			ID: "summary:containers", Type: TypeContainer, Summary: true,
			Name:     fmt.Sprintf("%d more containers", more),
			Security: SecurityNo, Count: more,
		})
	}
	return items
}

// rowSecurity is the security flag of a package row: the explicit value, or the
// legacy boolean of an older agent when no explicit value is present.
func rowSecurity(row models.PendingUpdate) string {
	switch row.Security {
	case models.SecurityYes:
		return SecurityYes
	case models.SecurityNo:
		return SecurityNo
	}
	if row.IsSecurity {
		return SecurityYes
	}
	return SecurityUnknown
}

func rowClass(row models.PendingUpdate) string {
	switch row.Class {
	case "kernel", "gpu_driver":
		return row.Class
	}
	return ""
}

// selectability says whether a package row may be ticked, and if not why. It
// is a convenience for the table; the root helper decides what is installed.
func selectability(it Item, packageManager string, stale bool) (bool, string) {
	switch {
	case !packageNamePattern.MatchString(it.Name):
		return false, NotSelectableInvalidName
	case stale:
		return false, NotSelectableListsStale
	case it.Held:
		return false, NotSelectableHeld
	case it.Class != "":
		return false, NotSelectableRebootClass
	}
	return packageManager == "apt", ""
}

// heldSet is every package held by rIOt or by something else.
func heldSet(report *models.UpdateInfo) map[string]bool {
	set := make(map[string]bool, len(report.HeldPackages))
	for _, name := range report.HeldPackages {
		set[name] = true
	}
	if report.OtherHolds != nil {
		for _, name := range report.OtherHolds.Packages {
			set[name] = true
		}
	}
	return set
}

func hasReason(state State, want Reason) bool {
	for _, r := range state.Reasons {
		if r == want {
			return true
		}
	}
	return false
}

// packageID makes an ID that is unique inside one host: a package listed for two
// architectures has two rows with one name.
func packageID(name string, seen map[string]int) string {
	return packageIDWithPrefix("pkg:", name, seen)
}

func packageIDWithPrefix(prefix, name string, seen map[string]int) string {
	seen[name]++
	if n := seen[name]; n > 1 {
		return fmt.Sprintf("%s%s#%d", prefix, name, n)
	}
	return prefix + name
}

// ActionInputFor is the one place that turns a host's stored facts into what
// ComputeActions decides from. The fleet answer and the command endpoint both use
// it, so what the page offers and what the endpoint accepts cannot differ
// (PATCH-DASH-001 slice 6). A report without a time is no report.
func ActionInputFor(in HostInput) ActionInput {
	out := ActionInput{DeviceStatus: in.Status, LastCheckAt: in.LastCheckAt}
	if in.UpdatesAt != nil && in.Updates != nil {
		out.PackageManager = in.Updates.PackageManager
		out.PatchActions = in.Updates.PatchActions
		out.AllowPatching = in.Updates.AllowPatching
	}
	return out
}
