package workspace

import "errors"

// ErrModulePath reports a repository whose [ModulePathFile] is missing or holds anything but one valid module path.
var ErrModulePath = errors.New(".module-path must hold the repository's module path")
