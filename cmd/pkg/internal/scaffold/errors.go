package scaffold

import "errors"

var (
	// ErrUnknownType is a variant pkg new doesn't offer.
	ErrUnknownType = errors.New("unknown type")
	// ErrUnknownLayout is a layout pkg new doesn't offer.
	ErrUnknownLayout = errors.New("unknown layout")
	// ErrInvalidName is a project name that doesn't start with a lowercase letter, end with a lowercase letter or digit,
	// and hold only lowercase letters, digits and - between.
	ErrInvalidName = errors.New("invalid name")
	// ErrInvalidModule is a module path the go command would reject.
	ErrInvalidModule = errors.New("invalid module path")
	// ErrNoRepository is a unit asked for outside a git repository: a unit needs one.
	ErrNoRepository = errors.New("a unit needs a git repository")
	// ErrOutsideRepository is a unit directory that isn't below its repository's root.
	ErrOutsideRepository = errors.New("unit directory outside the repository")
)
