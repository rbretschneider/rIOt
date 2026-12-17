// Package startentry names and removes the entry that starts the launcher at
// boot: the launchd plist on macOS, the scheduled task on Windows
// (AGENT-UPDATE-001 AD-002, AD-011, ADD 6.7). It runs only fixed programs by
// absolute path with fixed arguments.
package startentry

const (
	// Label is the launchd label.
	Label = "com.riot.agent"
	// PlistPath is the launchd plist.
	PlistPath = "/Library/LaunchDaemons/com.riot.agent.plist"
	// TaskName is the Windows scheduled task.
	TaskName = "rIOt agent"
)
