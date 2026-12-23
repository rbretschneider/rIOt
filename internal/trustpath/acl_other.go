//go:build !windows && !darwin

package trustpath

// checkACL: only macOS has the access lists the check reads.
func checkACL(path string) error { return nil }
