package cmd

import "errors"

var (
	// ErrBinary is returned for a --binary that isn't name=path, or repeats a name.
	ErrBinary = errors.New("--binary must be name=path, each name once")

	// ErrGoreleaseMemory is returned for a --gorelease-memory-mib below 1 or not a number.
	ErrGoreleaseMemory = errors.New("--gorelease-memory-mib must be at least 1")

	// ErrJobs is returned for a --jobs below 1 or not a number.
	ErrJobs = errors.New("--jobs must be at least 1")
)
