package filesystem

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for a disk or driver name that's empty or holds a character other than a lowercase
	// letter, a digit, "-" or "_", and is what [Disks.Disk] and [New] return for such a disk. The error names filesystem
	// and the name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrUndeclared fails startup for a key under the filesystem section naming no declared disk, a disk's driver naming
	// none the app lists, and a field of the app's driver sections whose key names none, and is what [Disks.Disk] returns
	// for a disk no code declares. The error names the key, the field or the disk, and the names there are.
	ErrUndeclared = fxwiring.ErrUndeclared

	// ErrChoiceRequired fails startup for a disk with no driver when the app lists several. The error names the key and
	// the drivers.
	ErrChoiceRequired = fxwiring.ErrChoiceRequired

	// ErrNothingDeclared fails startup for a disk when the app lists no driver, whatever the disk's entry says. The error
	// names the key.
	ErrNothingDeclared = fxwiring.ErrNothingDeclared

	// ErrInvalidBuild fails startup for a [ProvideDriver] constructor that doesn't return a factory of a [Driver], or the
	// name local given to one, for a [ProvideConfig] constructor that doesn't return a [Config], and for a field of the
	// app's driver sections of another type than its driver's section. The error names the types.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrDuplicateDisk fails startup for a disk declared twice. The error carries the name.
	ErrDuplicateDisk = errors.New("duplicate disk name")

	// ErrDuplicateDriver fails startup when two drivers are registered under one name. The error carries the name.
	ErrDuplicateDriver = errors.New("duplicate driver name")

	// ErrStarted is what [Disks.Disk] returns while the app runs for a disk nothing had asked for, which would never
	// open. The error carries the name.
	ErrStarted = errors.New("disk asked for after start")

	// ErrNotStarted is what every call to a disk fails with while the disk isn't open: before the app has started, and
	// once it has begun to stop. It's inside an [*fs.PathError], and the driver isn't called.
	ErrNotStarted = errors.New("disk not started")
)
