package launchproto

import "time"

const (
	busyTries = 10
	busyWait  = 100 * time.Millisecond
)

// retryBusy repeats op while it fails with IsBusy: at most 10 tries in about one
// second. Any other error is returned at once.
func retryBusy(op func() error) error {
	var err error
	for i := 0; i < busyTries; i++ {
		if err = op(); err == nil || !IsBusy(err) {
			return err
		}
		time.Sleep(busyWait)
	}
	return err
}
