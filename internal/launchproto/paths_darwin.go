package launchproto

// DefaultLayout is the macOS layout of ADD AD-003.
func DefaultLayout() (Layout, error) {
	return layoutFrom("darwin", "/opt/riot", "/etc/riot", "/var/lib/riot/launcher", "/var/log/riot",
		"/etc/riot/agent.yaml", "/var/lib/riot", "/usr/local/bin/riot-agent", ""), nil
}
