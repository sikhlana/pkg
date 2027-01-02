package check

import "errors"

// ErrFailed is returned by the runner [ProvideRunner] registers when the pull request breaks a rule. The report lists
// every broken rule.
var ErrFailed = errors.New("release check failed")
