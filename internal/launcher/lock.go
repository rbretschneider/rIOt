package launcher

import "errors"

// errLocked means another launcher holds the lock (exit code 5).
var errLocked = errors.New("another launcher holds the lock")
