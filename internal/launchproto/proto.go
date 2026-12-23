// Package launchproto is the contract between riot-launcher and the agent on
// macOS and Windows (AGENT-UPDATE-001 ADD Section 6): paths, environment
// names, file formats, tokens, a bounded strict reader and an atomic writer.
package launchproto

import (
	"regexp"
	"strings"
	"time"
)

// ProtocolVersion is the version of the environment and file contract.
const ProtocolVersion = 1

// Environment variables the launcher gives to the agent (ADD 6.1).
const (
	EnvProtocol      = "RIOT_LAUNCHER_PROTOCOL"
	EnvVersion       = "RIOT_LAUNCHER_VERSION"
	EnvLaunchID      = "RIOT_LAUNCHER_LAUNCH_ID"
	EnvSelfUpdate    = "RIOT_LAUNCHER_SELF_UPDATE"
	EnvReason        = "RIOT_LAUNCHER_REASON"
	EnvDetail        = "RIOT_LAUNCHER_DETAIL"
	EnvFailedVersion = "RIOT_LAUNCHER_FAILED_VERSION"
	// EnvPrefix is removed from the inherited environment before a start.
	EnvPrefix = "RIOT_LAUNCHER_"
)

// File names inside the launcher folder (ADD AD-003).
const (
	FileLauncher     = "launcher.json"
	FileLauncherBad  = "launcher.json.bad"
	FilePending      = "pending.json"
	FileStatus       = "status.json"
	FileConfirm      = "confirm.json"
	FileUninstall    = "uninstall.json"
	FileUninstallRes = "uninstall-result.json"
	FileLock         = "launcher.lock"
	DirStaged        = "staged"
	FileChecksums    = "checksums.txt"
	FileSignature    = "checksums.txt.sig"
)

// Bounds (ADD Section 11).
const (
	MaxStateFileBytes = 64 << 10
	MaxAgentBytes     = 64 << 20
	MaxMetaBytes      = 1 << 20
	MaxStarts         = 3
	ConfirmMinSeconds = 120
	ConfirmMaxSeconds = 420
	ConfirmInstall    = 300
)

// Origins of an update request.
const (
	OriginAuto    = "auto"
	OriginCommand = "command"
	OriginInstall = "install"
)

// Launcher states.
const (
	StateIdle     = "idle"
	StateReady    = "ready"
	StateTrial    = "trial"
	StateRollback = "rollback"
)

// Results of an update, and of an uninstall.
const (
	ResultInstalled    = "installed"
	ResultError        = "error"
	UninstallDone      = "unregistered"
	UninstallErrorText = "error"
)

// Refusal tokens (before the swap).
const (
	TokSignatureMissing = "signature_missing"
	TokSignatureInvalid = "signature_invalid"
	TokListMissing      = "list_missing"
	TokEntryMissing     = "entry_missing"
	TokHashMismatch     = "hash_mismatch"
	TokTooLarge         = "too_large"
	TokUnsafeFolder     = "unsafe_folder"
	TokVersionUnread    = "version_unreadable"
	TokVersionMismatch  = "version_mismatch"
	TokVersionNotNewer  = "version_not_newer"
	TokNoSpace          = "no_space"
	TokCopyFailed       = "copy_failed"
	TokStateUnreadable  = "state_unreadable"
	TokDownloadFailed   = "download_failed"
)

// Trial tokens (after the swap began).
const (
	TokSwapFailed   = "swap_failed"
	TokStartFailed  = "start_failed"
	TokCrashed      = "crashed"
	TokNoContact    = "no_contact"
	TokNotStable    = "not_stable"
	TokWrongVersion = "wrong_version"
)

var trialTokens = map[string]bool{
	TokSwapFailed: true, TokStartFailed: true, TokCrashed: true,
	TokNoContact: true, TokNotStable: true, TokWrongVersion: true,
}

// IsTrialToken reports whether tok ends a trial (a rollback) and not a refusal.
func IsTrialToken(tok string) bool { return trialTokens[tok] }

// Message builds the "token: plain words" form.
func Message(token, words string) string { return token + ": " + words }

// SplitMessage returns the token and the words of a Message. A text without a
// token returns an empty token.
func SplitMessage(msg string) (token, words string) {
	i := strings.Index(msg, ": ")
	if i <= 0 {
		return "", msg
	}
	tok := msg[:i]
	for _, r := range tok {
		if !(r >= 'a' && r <= 'z' || r == '_') {
			return "", msg
		}
	}
	return tok, msg[i+2:]
}

// Pending is pending.json, the request of the agent or of `stage`.
type Pending struct {
	Version        int       `json:"version"`
	ID             string    `json:"id"`
	Origin         string    `json:"origin"`
	TargetVersion  string    `json:"target_version"`
	FromVersion    string    `json:"from_version"`
	SHA256         string    `json:"sha256"`
	ConfirmSeconds int       `json:"confirm_seconds"`
	RequestedAt    time.Time `json:"requested_at"`
}

// Confirm is confirm.json, written by the agent.
type Confirm struct {
	Version      int       `json:"version"`
	LaunchID     string    `json:"launch_id"`
	PID          int       `json:"pid"`
	AgentVersion string    `json:"agent_version"`
	ConfirmedAt  time.Time `json:"confirmed_at"`
}

// UninstallRequest is uninstall.json.
type UninstallRequest struct {
	Version     int       `json:"version"`
	ID          string    `json:"id"`
	RequestedAt time.Time `json:"requested_at"`
}

// UninstallResult is uninstall-result.json.
type UninstallResult struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// UpdateState is the "update" part of launcher.json.
type UpdateState struct {
	ID             string    `json:"id"`
	Origin         string    `json:"origin"`
	TargetVersion  string    `json:"target_version"`
	FromVersion    string    `json:"from_version"`
	ShaNew         string    `json:"sha_new"`
	ShaOld         string    `json:"sha_old"`
	ConfirmSeconds int       `json:"confirm_seconds"`
	RequestedAt    time.Time `json:"requested_at"`
	Starts         int       `json:"starts"`
	UsedMS         int64     `json:"used_ms"`
	Reason         string    `json:"reason,omitempty"`
}

// FailedVersion is the remembered rolled-back version.
type FailedVersion struct {
	Version string    `json:"version"`
	Reason  string    `json:"reason"`
	At      time.Time `json:"at"`
}

// LastResult is the last finished update.
type LastResult struct {
	ID             string    `json:"id"`
	Origin         string    `json:"origin"`
	State          string    `json:"state"`
	SHA256         string    `json:"sha256"`
	TargetVersion  string    `json:"target_version"`
	RunningVersion string    `json:"running_version"`
	Message        string    `json:"message,omitempty"`
	At             time.Time `json:"at"`
}

// Running describes the current agent start.
type Running struct {
	LauncherVersion string `json:"launcher_version"`
	LaunchID        string `json:"launch_id"`
	PID             int    `json:"pid"`
	Confirmed       bool   `json:"confirmed"`
}

// State is launcher.json.
type State struct {
	Version int            `json:"version"`
	State   string         `json:"state"`
	Update  *UpdateState   `json:"update,omitempty"`
	Failed  *FailedVersion `json:"failed,omitempty"`
	Last    *LastResult    `json:"last,omitempty"`
	Running *Running       `json:"running,omitempty"`
}

var (
	idPattern      = regexp.MustCompile(`^[0-9a-f]{32}$`)
	shaPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionPattern = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)
)

// ValidID reports whether s is 32 lower-case hex characters.
func ValidID(s string) bool { return idPattern.MatchString(s) }

// ValidSHA reports whether s is a lower-case hex SHA-256.
func ValidSHA(s string) bool { return shaPattern.MatchString(s) }

// ValidVersion reports whether s is exactly x.y.z.
func ValidVersion(s string) bool { return versionPattern.MatchString(s) }

// ClampConfirmSeconds forces the confirmation time into 120..420 seconds; the
// move of an installation uses ConfirmInstall when none is given.
func ClampConfirmSeconds(origin string, secs int) int {
	if secs == 0 && origin == OriginInstall {
		return ConfirmInstall
	}
	return min(max(secs, ConfirmMinSeconds), ConfirmMaxSeconds)
}

// Validate checks a request read from disk.
func (p Pending) Validate() string {
	switch {
	case p.Version != ProtocolVersion:
		return "unknown version"
	case !ValidID(p.ID):
		return "bad id"
	case p.Origin != OriginAuto && p.Origin != OriginCommand && p.Origin != OriginInstall:
		return "bad origin"
	case !ValidVersion(p.TargetVersion):
		return "bad target version"
	case p.FromVersion != "" && !ValidVersion(p.FromVersion):
		return "bad from version"
	case !ValidSHA(p.SHA256):
		return "bad sha256"
	case p.RequestedAt.IsZero():
		return "no request time"
	}
	return ""
}
