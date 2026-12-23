//go:build !windows

package launcher

// ownByAdministrators is needed on Windows only: root owns what root creates.
func ownByAdministrators() error { return nil }
