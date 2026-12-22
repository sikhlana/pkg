package readme

import "errors"

var (
	// ErrNoRepository is a directory with no go.work at or above it, so its place in the repository is unknown.
	ErrNoRepository = errors.New("not inside the repository")
	// ErrNoModule is a directory outside tools/ and cmd/ with no go.mod, which has no README outline.
	ErrNoModule = errors.New("directory holds no module")
	// ErrExists is a README that readme new won't replace.
	ErrExists = errors.New("README already exists")
	// ErrNoOutline is a directory under tools/, which has no outline to write a skeleton from.
	ErrNoOutline = errors.New("no README outline")
)
