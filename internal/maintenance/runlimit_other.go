//go:build !linux

package maintenance

// ReadRunLimit answers that the setting cannot be read: detached maintenance
// exists only on Linux, so there is no limit to show.
func ReadRunLimit() RunLimit {
	return RunLimit{Origin: RunLimitUnreadable, Fault: ErrUnsupported}
}
