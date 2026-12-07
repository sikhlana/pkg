package main

import "errors"

var (
	errBinary          = errors.New("--binary must be name=path, each name once")
	errCheckFailed     = errors.New("release check failed")
	errDirtyTree       = errors.New("the working tree has uncommitted changes to tracked files")
	errGoreleaseMemory = errors.New("--gorelease-memory-mib must be at least 1")
	errJobs            = errors.New("--jobs must be at least 1")
	errNoToken         = errors.New("GITHUB_TOKEN is empty; set it, or pass --dry-run")
)
