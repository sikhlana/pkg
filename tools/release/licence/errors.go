package licence

import "errors"

var (
	// ErrListing reports a module whose dependencies couldn't all be listed: go list exited non-zero, or a package
	// outside the standard library had an error, a dependency error or no module.
	ErrListing = errors.New("listing dependencies failed")
	// ErrTimeout reports a module's listing that didn't finish within [GoList.Timeout].
	ErrTimeout = errors.New("go list timed out")
)
