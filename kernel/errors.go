package kernel

import "errors"

// ErrMissingFlag is returned by App.Run for a command whose root wasn't built by App.RootCommand. The error names the
// first flag missing.
var ErrMissingFlag = errors.New("missing kernel flag")

// ErrRunSet is the error [App.CommandFrom] panics with for a command that already has a Run or RunE. The error names the
// command.
var ErrRunSet = errors.New("command already has a Run or RunE")
