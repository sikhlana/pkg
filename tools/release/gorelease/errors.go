package gorelease

import "errors"

var (
	// ErrTimeout reports a gorelease run that didn't finish within its timeout.
	ErrTimeout = errors.New("gorelease timed out")
	// ErrMemoryLimit reports a gorelease run stopped because its resident memory passed the runner's memory limit.
	ErrMemoryLimit = errors.New("gorelease exceeded its memory limit")
)
