package fxwiring

import "errors"

var (
	// ErrInvalidName fails startup for an instance or declared name that's empty or holds a character other than a
	// lowercase ASCII letter, a digit, "-" or "_", and is what [Wiring.CheckName] returns for one. The error names the
	// module and the name. A module re-exports it under its own name.
	ErrInvalidName = errors.New("invalid name")

	// ErrUndeclared fails startup for a name operator config gives that nothing declared, and is what
	// [Wiring.Choose] returns for a chosen name nothing declared. The error names the module, the config key and the
	// declared names. A module re-exports it under its own name.
	ErrUndeclared = errors.New("undeclared name")

	// ErrChoiceRequired is what [Wiring.Choose] returns when nothing was chosen among several declared names. The error
	// names the module, the config key and the declared names. A module re-exports it under its own name.
	ErrChoiceRequired = errors.New("choice required")

	// ErrNothingDeclared is what [Wiring.Choose] returns when nothing was declared to choose from, whatever was chosen,
	// since that's a wiring problem rather than an operator's. The error names the module and the config key. A module
	// re-exports it under its own name.
	ErrNothingDeclared = errors.New("nothing declared")

	// ErrInvalidBuild fails startup for a build given to [Wiring.Instance] or [Wiring.Singleton] that doesn't take what
	// it passes or doesn't return one value, optionally followed by an error, nil and variadic builds included; for a
	// spec given to [Wiring.Instance] that isn't a constructor returning exactly the spec its build takes; and for names
	// given to [Wiring.CheckNames] that isn't a constructor returning []string. The error names the module, the
	// instance when there is one, and the types involved. A consumer's spec constructor can produce it, so a module
	// re-exports it under its own name.
	ErrInvalidBuild = errors.New("invalid build")
)
