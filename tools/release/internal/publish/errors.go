package publish

import "errors"

// ErrPathMajor reports a VERSION whose major the module path doesn't take, which the go command would never resolve.
var ErrPathMajor = errors.New("VERSION's major doesn't match the module path")

// ErrProxyStatus reports a non-200 response from the module proxy.
var ErrProxyStatus = errors.New("unexpected module proxy status")

// ErrDirtyTree is returned by the runner [ProvideRunner] registers when tracked files differ from HEAD: VERSION files
// are read from the working tree and new tags go on HEAD, so the two must agree.
var ErrDirtyTree = errors.New("the working tree has uncommitted changes to tracked files")
