package filesystem

import (
	"context"
	"fmt"

	"github.com/spf13/afero"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

//go:generate mockgen -typed -destination=mock_driver_test.go -package=filesystem_test . Driver
//go:generate mockgen -typed -destination=mock_afero_test.go -package=filesystem_test github.com/spf13/afero Fs,File

// driverKind is the kind a disk's driver is chosen among, in errors.
const driverKind = "driver"

// drivers registers the drivers disks are on, in the group group:"filesystem:driver::registered".
var drivers = fxwiring.FactoriesOf[Driver](wiring, driverKind, ErrDuplicateDriver)

// Driver is where a disk's files are. [Disks] builds one for each disk in use. Building one opens nothing.
//
// An [*FS] is what calls the filesystem a driver opens, from any number of goroutines at once, and it decides what names
// and modes mean before it does. The filesystem keeps these promises in return:
//
//   - A name arrives relative to the disk's root, without a leading slash and cleaned, in the form [fs.ValidPath] asks
//     for except that it may not be UTF-8. The root arrives as ".", and never to be removed or renamed.
//   - No name leads to anything outside the root, through a symbolic link included, wherever the driver can prevent it.
//   - The mode of a new file or directory arrives with its permission bits alone, and the one Chmod is given whole. A
//     driver that can't keep them says so. Opening a file that's there leaves its mode, and MkdirAll that of a directory.
//   - Creating or renaming something fails when its parent isn't there, and MkdirAll makes every missing one, without
//     failing because another caller made it first. MkdirAll's error for a file where a directory should be doesn't match
//     [fs.ErrExist], which tells whoever makes a file's parents that the file is there.
//   - Of several callers that create one name exclusively, with O_EXCL or Mkdir, one succeeds, and the others fail with an
//     error matching [fs.ErrExist].
//   - Renaming a file over another replaces it with no moment at which neither is there, or fails as unsupported and
//     changes nothing. Whoever has the replaced file open goes on reading it.
//   - Renaming a file over a directory, or a directory over a file, over one that holds something or into itself, fails
//     and changes nothing. Unless it's into itself, the error doesn't match [fs.ErrNotExist], since both names are there.
//     A directory renamed over an empty one may replace it or fail. What's renamed to its own name stays as it was,
//     whether that fails or not. What's renamed to another keeps its mode, and so does all that's in it, where the driver
//     keeps modes.
//   - Remove fails for a directory that holds something, and leaves it as it was.
//   - Nothing is under a file, so opening, describing, changing or renaming a name there, and Remove, fail with an error
//     matching [fs.ErrNotExist]. Creating something there fails too, and so does renaming something to there, with any
//     error but one matching [fs.ErrExist].
//   - RemoveAll returns no error when nothing is at the name. It may fail for a name under a file, as the os package's
//     does: an [*FS] looks at the parents then, and returns none.
//   - A file keeps the contracts of the io interfaces it has, at offsets too, where calls may come at once, so any function
//     of io works on it. The flags it's opened with, its position and its length do what they do to an [os.File]: O_TRUNC
//     empties a file that's there and is opened to write, with O_CREATE or without and though nothing is written, and
//     O_CREATE alone doesn't. A write to one opened with O_APPEND, to read too or not, goes to the end of what the file
//     holds by then. One opened only to read refuses a write, and one opened only to write a read. Reading a directory as
//     a file fails, and so do opening one to write and listing a file.
//   - A file's Name is the name it was opened by. What Stat and a listing return says the same of anything but a symbolic
//     link, which a listing describes as itself, and doesn't change afterwards.
//   - A listing read a few entries at a time gives each once, never more than it's asked for and never none without an
//     error, and then io.EOF by itself, never beside the last of them. One asked for no number of entries, 0 or less, gives
//     all that are left, and no error.
//   - Errors match [fs.ErrNotExist], [fs.ErrExist] and [fs.ErrPermission] where they apply and nowhere else, and
//     [errors.ErrUnsupported] for what the storage can't do. Nothing returns no error for what it didn't do.
//   - One whose storage has symbolic links implements [afero.Lstater], so that walking a tree doesn't follow them, lists one
//     that leads nowhere too, and removes a link rather than what it leads to.
type Driver interface {
	// Open returns the disk's filesystem, having proved within ctx that its files can be reached. ctx ends as soon as
	// every disk has opened, or one has failed to, so it bounds connecting and nothing later: a driver that needs a
	// context for longer makes one here, and ends it in [Driver.Close], or before a failed Open returns. An Open that
	// fails releases all it acquired, an attempt still under way included, since Close isn't called after it. It may be
	// called again after Close, when the app starts again.
	Open(ctx context.Context) (afero.Fs, error)

	// Close releases what [Driver.Open] acquired, even when ctx has ended, and ends every call still waiting. What
	// becomes of a file still open is the driver's to say. It's called once after each Open that succeeded.
	Close(ctx context.Context) error
}

// ProvideDriver registers the driver name, which a disk's driver key may then choose. constructor can take anything fx
// can supply, and returns a factory, optionally followed by an error: a func taking a disk's name and the section its
// entry holds under name, of the driver's own section type, and returning the disk's driver, any type implementing
// [Driver], optionally followed by an error. The factory checks its section, and runs once for each disk something asks
// for, given a zero section when the app's [Config] names none for it. A problem it returns fails whatever asked, under
// the section's key, so it returns configvalidator's errors as they are.
//
// anns are applied to constructor after ProvideDriver's own, and are for its inputs; one that tags the result fails
// startup with fx's error. An invalid name fails startup with [ErrInvalidName], a name registered twice with
// [ErrDuplicateDriver], and a constructor of another shape, or the name local, which [ProvideLocal] keeps, with
// [ErrInvalidBuild].
func ProvideDriver(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if name == localName {
		return fx.Error(fmt.Errorf("%w: filesystem: driver name %q is reserved for filesystem's local driver, which "+
			"ProvideLocal registers", ErrInvalidBuild, name))
	}

	return drivers.Provide(name, constructor, anns...)
}
