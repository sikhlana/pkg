# Design

## Context

See proposal.md for why, and specs/ for the behaviour. What shapes the approach, read from the sources of the pinned versions (afero
1.16.1, its sftpfs 1.15.0, `pkg/sftp` 1.13.13, Go 1.27) and run on 2027-01-02, the SFTP parts against OpenSSH's `sftp-server`:

- `afero.Fs` has thirteen methods and no context. `afero.File` is a reader, writer, seeker and closer, at offsets too. Its own
  module needs only `golang.org/x/text`, and viper already brings it into every app that uses configloader.
- afero's functions, such as `ReadFile(fs, name)`, are methods on its struct `afero.Afero` too. Of those, `WriteReader` and
  `SafeWriteReader` return no error when the file can't be created. `GetTempDir` panics when it can't make a directory under the
  operating system's temporary path, and `TempFile` and `TempDir` use that path when given no directory. `Exists` doesn't see a
  missing file through a wrapped error.
- `BasePathFs`, afero's way to confine a local disk, compares names only. A symbolic link in the root read and wrote files outside it.
- `os.Root` refuses such a link, and has every method `afero.Fs` asks for with `*os.File` in place of `afero.File`. It names an opened
  file by its full path, and refuses a leading slash, removing its own root, an absolute link even to somewhere inside, and creating
  with any mode bit but the permissions, so `MkdirAll(dst, info.Mode())` fails.
- `MemMapFs`, afero's memory filesystem, passes `fstest.TestFS` and `iotest.TestReader`, and accepts what a disk refuses: Decision 6
  has the list.
- afero's SFTP driver returns no error from `RemoveAll` and a file's `WriteAt`, and does neither. It sets a file's mode each time it
  opens one, to read included, and reading a directory in parts never ends. Its file type hides the one `io.Copy` is quick with: 8 MiB
  over a 20ms round trip took 5.9s, and 0.14s with `pkg/sftp`'s own.
- `pkg/sftp` takes a context for listing a directory and nothing else. A call to a server that stopped answering waits until the
  connection closes, and then fails.
- When a session is lost, `pkg/sftp`'s error matches `io.EOF` under `errors.Is`, so a cut-off download looks finished to code that
  checks it that way.
- `pkg/sftp`'s client writes an appended part at the offset it keeps, 0 in a file just opened, and counts on the server to put it at the
  end. OpenSSH does. Its own server doesn't, and overwrote the start of a file.
- Its `WriteTo`, which `io.Copy` uses, looks the size up by name unless told otherwise, and fails once the name has gone. Its `ReadFrom`
  returns no error when a send fails with an error that wraps `io.EOF`.
- OpenSSH ends the whole SFTP session over a name with a NUL byte. It answers a bare failure, which matches no `fs` error, for a
  directory or an exclusive file that exists, a directory that isn't empty, and a plain rename over a file. Its
  `posix-rename@openssh.com` extension does replace one.
- `sshclient.Client` is one connection that never reconnects, bounded as it connects and watched by keepalives, which count a silent
  server as lost within two intervals, 30s by default.
- A start hook's context ends with the time allowed for starting, 15s by default in `kernelrun`.

## Goals / Non-Goals

**Goals:**

- One place that decides what a name and a mistake mean, so a test on the memory driver says something about production.
- A driver contract small enough that an existing afero backend needs two methods around it.
- No success reported for work that wasn't done, by our code or by what it's built on.

**Non-Goals:**

- `io/fs`. A disk is an `afero.Fs`, so `afero.NewIOFS(disk)` gives an `fs.FS` to whatever wants one.
- A context per call. The interface has none, and binding one to a disk would reach no driver: only `pkg/sftp`'s listing could use it.
  A call ends by itself, when the connection is lost or when the app stops.
- Whole-file writes that appear at once. Writing under another name and renaming does that on every driver, and the README shows it.
- A way through a dialer. sshclient's config has no `dialer` key, and that's where one belongs, for commands too. A follow-up.
- Object stores, a default disk, a read-only disk, a limit on memory, copying between disks, URLs, spans and metrics. Each can be
  added later without breaking what's here.

## Decisions

### 1. Drivers give an afero.Fs, and apps get an FS of our own

```go
// Driver is where a disk's files are.
type Driver interface {
	Open(ctx context.Context) (afero.Fs, error)
	Close(ctx context.Context) error
}

// FS is a disk. It is an afero.Fs, and has afero's functions as methods.
type FS struct { /* unexported */ }

var _ afero.Fs = (*FS)(nil)
var _ afero.Lstater = (*FS)(nil)
```

`Open` gives the filesystem, rather than a driver being one, since `afero.Fs` already has an `Open`. That also makes any afero backend a
driver with two short methods, and leaves no moment when a driver has files and isn't open.

`FS` has the methods `ReadFile`, `WriteFile`, `WriteReader`, `SafeWriteReader`, `ReadDir`, `Exists`, `DirExists`, `IsDir`, `IsEmpty`,
`Walk`, `WalkDir`, `Glob`, `TempFile` and `TempDir`. Embedding `afero.Afero` would give nearly all of them for nothing, and was the
first idea. It would also give an app the two that lose a file without a word and the one that panics, and an exported field that
anyone can replace while others use the disk. So each is a method of its own:

- `WriteReader`, `SafeWriteReader`, `Exists`, `DirExists`, `IsEmpty` and `Glob` are written here, since afero's hide an error. Its `Glob`
  returns nothing for a directory it couldn't read, so an app polling an inbox would take an outage for an empty one. Ours leaves out only
  what isn't there. `SafeWriteReader` creates exclusively, where afero's looks first and creates after. Systems differ on a name under a
  file: a local disk says that it isn't a directory, OpenSSH that nothing is there, and another server only that it failed. So when
  `Exists` or `DirExists` gets any error but not existing, it asks about the parents from the top down. At a file the answer is no. At
  another error, or when every parent is a directory, as for a file in one the user may not search, the first error is returned. So a
  server that's down is asked once more and not once a parent;
- `TempFile` and `TempDir` are too: with no directory given they use the root, and they see through a wrapped error when a name is
  taken, which afero's don't;
- `ReadFile`, `WriteFile`, `ReadDir`, `IsDir`, `Walk` and `WalkDir` call afero's function with the disk.

`GetTempDir`, `FileContainsBytes` and `FileContainsAnyBytes` are left out: the first is about the operating system's directory, and the
other two can be called from afero with the disk.

`FS` returns the driver's file as it is. A wrapper would hide `io.WriterTo`, `io.ReaderFrom` and `syscall.Conn`, which `io.Copy` and
`net/http` look for.

`Driver`'s godoc is the contract its authors keep, and the suite checks what a test can see of it:

- building one opens nothing. `Open` proves the files can be reached. One that fails releases all it acquired, attempts under way
  included, since `Close` isn't called after it, as with cache's stores;
- names arrive as Decision 4 leaves them, and modes with their permissions only;
- a file's `Name` is the name it was opened by, and what `Stat` or a listing returns doesn't change afterwards;
- errors match `fs.ErrNotExist`, `fs.ErrExist` and `fs.ErrPermission` where they apply, and `errors.ErrUnsupported` for what the storage
  can't do. Nothing returns no error for what it didn't do;
- renaming over a file leaves no moment without one, or fails as unsupported and changes nothing. `Remove` of a directory that holds
  something fails and leaves it. Of several callers that create one name exclusively, one succeeds;
- `Close` ends every call still waiting. What becomes of a file still open is the driver's to say.

### 2. Config and drivers work as cache's do

```go
type Config[S any] map[string]DiskConfig[S]

type DiskConfig[S any] struct {
	Driver  string      `mapstructure:"driver"`
	Local   LocalConfig `mapstructure:"local" validate:"-"`
	Drivers S           `mapstructure:",squash"`
}

func ProvideDisk(name string) fx.Option
func ProvideDriver(name string, constructor any, anns ...fx.Annotation) fx.Option
func ProvideLocal() fx.Option
func ProvideMemory() fx.Option
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option
```

`S` is the app's struct of sections, one field per driver besides `local`, whose section is always there as cache's `memory` is. So
`local` is a name only `ProvideLocal` registers. A driver's constructor returns a factory,
`func(name string, section C) (Driver, error)`. All of it goes through `fxwiring.FactoriesOf`, `Choose`, `Declare` and `CheckNames`.

The key is `driver`, which is what anyone configuring file storage calls it, and the named things are disks. In dialer and queue
"backend" already means the part that plugs in.

Two things follow dialer rather than cache. A disk's driver is built when something first asks for the disk, and its factory returns
what's wrong with its section as it is, which filesystem puts under `filesystem.<disk>.<driver>`. Cache has each store build that key
itself, which would be one more thing for an app's own driver to get right.

A disk is asked for by name, `Disks.Disk("uploads")`, in the constructor of what uses it, as a cache is from `Caches`.

### 3. One owner opens the disks, and a driver makes its own context

`Disks` has the only hook. As the app starts it opens every disk asked for, all at once, since a server can take 10s to answer and the
start hooks have 15s between them. The first that fails ends the others' attempts, and those that opened are closed. Whoever uses a disk
takes `*Disks` in its constructor, so this hook runs before theirs and stops after.

A hook in each driver, the first idea, would open a disk nobody uses, leave the order to fx, and give nothing without fx.

The context `Open` gets ends as the start hooks do, so it bounds connecting and nothing later. A driver that needs one for longer makes
it in `Open`, and ends it in `Close` or when `Open` itself fails. `Open` may be called again after `Close`.

Between the two, `FS` holds the filesystem in an atomic pointer. Before and after, each call fails with an `*fs.PathError` around
`ErrNotStarted`.

Without fx, `New` takes drivers by the disks' names:

```go
type Params struct {
	Lifecycle fx.Lifecycle
	Drivers   map[string]Driver
}

func New(p Params) (*Disks, error)
```

### 4. Names and the root are settled before the driver

`FS` turns each name into the form `fs.ValidPath` describes: it drops leading slashes, cleans what's left, and refuses an empty name, one
with a NUL byte, and one whose first element is `..` once cleaned. A driver gets nothing else, which its contract says, and `.` for the
root. `fs.ValidPath` itself isn't called, since it also refuses a name that isn't UTF-8. A partner's server can hold one, and a file that
shows in a listing should open. A system that takes only UTF-8, as macOS's does, refuses it by itself.

A leading slash is accepted because afero code is full of them and its memory filesystem takes them. Climbing out is refused rather than
cut off at the root, which would turn a mistake into another file's name. Cleaning is by the text, so `a/../b` is `b` even where `a` is a
link: one rule for every driver matters more than a link in the middle of a name.

Removing or renaming the root is refused here too. On SFTP it would take the configured directory away, and afero's memory filesystem
is unusable without its root. Refusing the NUL byte protects everyone else on an SFTP session, as sshclient does for commands.

A new file's or directory's mode is cut to its permission bits here as well. `os.Root` refuses the rest, and the memory filesystem ignores
it, so copying a tree with each file's own mode would pass a test and fail on a disk.

Every error `FS` makes is an `*fs.PathError` matching `fs.ErrInvalid`, `fs.ErrNotExist` or `ErrNotStarted`, as the standard library's
are, so no sentinel of its own is needed for names.

### 5. Local is os.Root

The `local` driver opens an `os.Root` on its `root` and adapts it. The file it returns embeds `*os.File`, so every quicker way of copying
stays, and reports the name the disk was given. It implements `LstatIfPossible`, so `Walk` sees links as links, and afero's
`SymlinkIfPossible`, which `FS` doesn't pass on and the suite uses to check what's said of links.

An absolute link is refused even when it leads back inside, which is `os.Root`'s rule. The README says to make links relative.

`BasePathFs` with a check for links was the alternative. The check and the use would be two steps, and `os.Root` does both in one.

A `root` that doesn't exist fails startup. Creating it would hide a volume that didn't mount, and the app would write to the
container's own disk until it restarts.

### 6. Memory is afero's MemMapFs, corrected

A wrapper under one lock checks first what a disk's own system would:

| MemMapFs on its own | Corrected |
|---|---|
| Writes, makes a directory or renames with no parent there, creating it | Fails as not existing |
| Does the same under a file, and makes a directory over one | Fails |
| Removes a directory that isn't empty, and leaves its files behind | Fails |
| Renames a file over a directory, and a directory over a file, over another or itself, or into itself | Fails |
| Renames a missing file to its own name without an error | Fails as not existing |
| Refuses to open a file without write permission through `OpenFile`, to read it too | Opens it to read |
| Opens a directory to write, and reads one as an empty file | Fails |
| Creates a file that's there as a new one, which those who have it open don't see, with a new mode | Empties the one that's there |
| Sets a zero time and an owner of -1 as they are | Leaves what was there |
| Returns information, from `Stat` and from a listing, that follows a file as it changes | Returns a copy |
| Takes any offset and whence to seek with, one before the start included | Fails |
| Panics when it reads or writes before the start | Fails |
| Ends a read at an offset past the end with `io.ErrUnexpectedEOF` | Ends it with `io.EOF` |
| Writes an appended part where the file ended when it was opened, and takes an offset there | Writes it at the end, and fails |
| Reads a file that was opened only to write | Fails |
| Says that a closed file is closed with an error of its own, or does what it's asked | Fails, matching `fs.ErrClosed` |
| Takes a file's closing for a change to it | Leaves its time |

Those about an open file need a file type of ours around afero's. Its storage and reading stay, and the order and paging of its listings,
which pass the standard library's own tests.

Two alternatives were turned down. A filesystem of our own in memory is more to own, for parts that already work. A temporary directory
under `os.Root` would behave exactly as a disk, and needs a writable one, which a container with a read-only root doesn't have, and
leaves files behind after a crash.

The suite of Decision 8 says whether the table is complete. If correcting it comes to more code than the storage it corrects, writing our
own is the better trade, and this decision is taken again.

### 7. SFTP goes through sshclient, over one connection

The module is `ssh/sshfilesystem`, since it's built on sshclient, takes that one's `Config` into its own section and changes when it does.
A group for it alone would say nothing its name doesn't. It registers the driver as `sftp`, which is what an operator calls it, so here
the package's name and the `driver` it serves differ. `sshfilesystem.Config` holds `root` and `client`, an `sshclient.Config`, as
rediscache holds its client's. Its `Settings` embed sshclient's, for the connect timeout and keepalive, and apply to all the app's SFTP
disks.

**The connection.** The driver keeps one SSH connection with one SFTP session on it, or the attempt to make them, under a mutex. A call
takes it, joins the attempt, or starts one. The attempt runs on a context made in `Open` and ended in `Close`, since the calls have none.
sshclient bounds its own part, and the driver gives starting the session the same connect timeout: `sftp.NewClient` takes no context, so
it runs beside a timer, and closing the SSH connection ends it. An `Open` that fails or gives up ends the context itself, so a connection
that comes late is closed. A goroutine waits for the session to end, which it does when either is lost, then closes the SSH connection and
forgets both. The next call connects again, and logs it.

A call that was under way isn't sent again, unlike a dial in sshdialer: a dial that failed did nothing, and a removal or a rename may have
been done. sshdialer's code for this is about a hundred lines and much the same, but it follows only the SSH connection and isn't opened
again after it closed. Sharing it now would settle its shape from one finished user. A follow-up, once both are out.

**What the server's answers mean.** Every error becomes an `*fs.PathError` with the name the disk was given:

- a bare failure from creating a directory or an exclusive file is looked into with one more request, and becomes `fs.ErrExist` when
  something is there;
- a bare `io.EOF`, `fs.ErrNotExist`, `fs.ErrPermission` and a `*sftp.StatusError` are the server's answers, and a closed file, a bad
  offset, a bad `whence` and the `syscall.ENOTDIR` that `MkdirAll` makes over a file are the caller's mistakes. Each counts inside an
  `*fs.PathError` too, which some of its methods return. Any other error from `pkg/sftp` is a loss: a send on a broken connection gives
  the socket's own error, and a wait gives one that wraps `io.EOF`. It becomes the driver's `ErrConnectionLost` with why, no longer
  matches `io.EOF`, and closes the session, so the next call connects again. Going by whether the session has ended would miss a send that
  fails just before that's noticed, and would turn a real end just before a loss into one;
- an error from the reader or writer a caller copies with is the caller's, and passes through as it is;
- "unsupported" from the server, or from `pkg/sftp` for an extension the server lacks, such as the one for syncing, becomes
  `errors.ErrUnsupported`;
- removing a tree that isn't there succeeds, where `pkg/sftp` fails;
- renaming uses OpenSSH's extension. Without it, renaming over a file fails as unsupported. Removing the target first would work, and
  leave a moment, or after a loss for ever, with neither.

**Files.** The driver's file type wraps `pkg/sftp`'s and translates each method's error. It has `WriteTo`, which `io.Copy` is quickest
with, with the option to look the size up by handle, so a file that's replaced or removed while it's open still copies. It has a
`ReadFrom` of its own, which fills 32 KiB before each write. `pkg/sftp`'s can't be used, because it takes a failed send for the end of the
source. Leaving it out would have `io.Copy` send whatever size the source gives: 1 MiB from a reader of 4 KiB parts took 256 writes, each
a round trip, in place of 32. (The first review of tier 3 had `WriteTo` taken out, and that option with it: see the end.)

**Reading ahead.** Only `io.Copy` of the file itself finds `WriteTo`. `io.CopyN`, `io.TeeReader` and `io.SectionReader` put a reader of
their own around the file, `http.ServeContent` uses the first, and `io.ReadAll`, `bufio.Scanner` and `json.Decoder` read for themselves.
Each read then waits for its own round trip: 1 MiB at 20ms took 0.35s to 0.75s, and 5.9s with a scanner, against 0.07s. So the file reads
ahead. The first read asks for 32 KiB, and each that finds nothing held asks for twice the last, up to 1 MiB, which `pkg/sftp` splits and
asks for together. All of those took 0.15s with a prototype, in 6 requests one after another.

`Read` and `ReadAt` each have what they hold, since `io.SectionReader` uses the second. `ReadAt` reads ahead only when it goes on from
where the last one ended, so one that jumps about costs what it asks for, and one that comes while another is waiting goes straight to the
server, as `io.ReaderAt` allows several at once. Anything else that moves or changes the file through the same handle, a seek, a write or
a truncation, drops what's held and starts small again. An error that ends a request comes once what arrived before it has been read. What
another client writes meanwhile can be missed by up to what's held, as on a network mount. The cost is up to 1 MiB for each file being
read, freed at its end and when it's closed. A `bufio.Reader` around the file does as much, and was turned down: a caller would have to
know, and it can't seek.

A file opened for appending looks its size up before each write and writes there, and still asks the server to append. That's one more
round trip a write. Where the server does as asked, the offset is ignored and nobody's write is lost. Where it doesn't, two clients
appending at once can still overwrite each other, which the README says.

Opening a name for reading asks what it is first, one round trip, because not every server lets a directory be opened as a file. A
directory gets a file type that lists.

**Copying.** Writes aren't sent ahead: an upload sends 32 KiB and waits, so 8 MiB took about 6s at 20ms. Its option to send them together
can leave a hole in the file when one fails, which looks like a file of the right length. So it stays off.

**Modes.** `pkg/sftp` sends none when it creates a file, and the server's umask decides. Setting it afterwards is a second request, which
servers that only take drops often refuse, and a refusal would have to fail the write or be hidden. So the mode isn't sent, the README
says so, and `Chmod` is there for an app that needs it.

**The root.** `Open` checks that it's a directory. The client can't confine a symbolic link on the server; only the server can, with a
chroot. The README says so.

### 8. The suite

`testing/filesystemtest` has two functions:

```go
func Conformance(t *testing.T, newDriver func(t *testing.T) filesystem.Driver)
func New(t *testing.T) *filesystem.FS
```

`Conformance` builds a disk over the driver through `filesystem.New`, so a driver is tested as an app uses it, and runs a case for each
promise, each on a driver of its own. Files go through `testing/iotest.TestReader`, which checks reading, seeking and reading at offsets
together, and through every function and wrapper of `io` that takes a reader or a writer, since any of them should work on a disk's file
as it is, and `io.Copy` alone would show only the quick way. Each call to the driver has 5s, and a case fails when one doesn't return. What
`errors.ErrUnsupported` may excuse is the list in the spec and no more, so a store without offsets can pass and one that pretends can't.

What's said of symbolic links needs one to be made, which `FS` has no method for. The suite keeps the filesystem `Open` returned, makes
links through afero's `Linker` when it has that, and says that links weren't checked when it doesn't. Whether closing ends a waiting call
can't be checked here, since the suite has no hold on what a driver talks to. The contract asks for it, the documentation says to test it,
and the SFTP driver's own tests do.

It's tested against drivers that each break one promise, afero's own SFTP driver's faults among them.

`New` returns an open memory disk that closes with the test. `*FS` is a struct, so a test can't put its own in its place, and building
one by hand takes a lifecycle.

`filesystem`'s own tests can't use the suite, since each module would need the other. So the suite is written beside tier 1 and run over
its two drivers from the workspace before that tier is merged, and its own tests run it over them from then on.

### New dependencies

- `github.com/spf13/afero` v1.16.1, in `filesystem`: the interface drivers are written to, its functions, and the memory storage. An
  interface of our own would mean adapters for every backend that exists for it. It's maintained, Apache 2.0, and already in the build of
  an app that uses configloader.
- `github.com/pkg/sftp` v1.13.13, in `sshfilesystem` alone: the SFTP client, BSD, maintained, and the version that fixes GO-2026-7077.
  Nobody should write that protocol again. Its server is used in tests.
- afero's `sftpfs` is left out, for what Context says of it.

## Risks / Trade-offs

- [A file written with mode 0600 on an SFTP disk gets the server's mode, so others on the server may read it] → Documented beside the
  driver's config and in its godoc. An app that minds calls `Chmod`, whose failure it sees.
- [A cancelled request doesn't stop a file operation] → It ends with the connection, within 30s of a server going silent by default. A
  server that answers keepalives and never the request holds its caller until the app stops. Documented.
- [An upload over SFTP goes at 32 KiB a round trip] → Documented, with the reason. `ReadFromWithConcurrency` with a check of the length
  afterwards is a follow-up if someone needs it.
- [A file being read over SFTP holds up to 1 MiB, so a hundred downloads at once hold 100 MiB] → It grows only while a file is read in
  order, and goes when the reading ends. Documented. A setting for it is a follow-up, if someone needs one.
- [While an SFTP server can't be reached, each call waits for the attempt: up to the connect timeout for every address, 10s by default,
  and once more for the session] → Calls share one attempt, and a server that refuses connections fails at once. Documented, with the
  setting.
- [All users of an SFTP disk share one connection, so a loss fails all their open files] → Documented. Two disks over one server give two
  connections.
- [The memory driver holds whatever is written to it, without a limit] → The README says it's for development and tests. afero's storage
  counts nothing, and a limit can be added to the wrapper later.
- [afero's interface asks for more than some storage can do, such as writing at an offset] → The contract says to fail as unsupported, and
  the suite checks that it does.
- [A new afero release could change what the wrapper relies on] → The suite runs over both drivers on every update.
- [A symbolic link on an SFTP server can lead out of the root] → Only the server can prevent that. Documented, with how.

## Migration Plan

It starts once add-dialer's last tier has merged, since both change the same shared files. Three pull requests, in order, since a module
can only require published versions of its siblings:

1. `filesystem` 0.1.0, after running the suite over it from the workspace.
2. `testing/filesystemtest` 0.1.0, with `filesystem` 0.1.1, whose README then lists its test helper.
3. `ssh/sshfilesystem` 0.1.0, with `docs/filesystem.md`, the pointers in `docs/ssh.md` and sshclient's README, the corrected sentence in
   `docs/layout.md`, and the archive.

Each also bumps `cmd/pkg` by a patch, for the module index. Nothing changes for an app until it lists the Module, and there is nothing to
roll back beyond that.

At archive, the rationale of Decisions 1, 3, 4, 5, 6, 7 and 8 moves to `docs/filesystem.md`. Follow-ups:

- a `dialer` key for sshclient, which this driver would then have too;
- the connection code sshdialer and this driver each have;
- a setting for how far an SFTP file reads ahead;
- reporting `WriteReader` and `SafeWriteReader` to afero;
- the reason that the record of a reconnect gives, which is wrong when `pkg/sftp` itself gave up the session over an answer that made no
  sense: it says that the server ended it;
- flags that SFTP has nothing for besides `os.O_SYNC`, such as `O_NOFOLLOW`, which are ignored;
- a server that sends data packets of no length, which no server tried does: it can end a large read early, or keep a small one going;
- the two races left. A caller of `Mkdir` who loses to one that removes the directory within a round trip can get the server's bare
  refusal. So can a `Rename` over a file that goes meanwhile, on a server without OpenSSH's extension;
- opening a named pipe to write, or with `os.O_CREATE`, which holds up the disk until somebody is at the other end;
- for sshclient, counting any data that arrives as a sign of life, as OpenSSH's client does. A slow link would then never be taken for a
  dead one, whatever is read over it.

## Decided during implementation

Task 1.2 checked the Context against afero 1.16.1 and Go 1.27.5, each claim about afero and `os.Root` by a test or in the source, and
found them right. It also found what the Context leaves out:

- `afero.Walk` returns the error a function ends a walk with: `filepath.SkipAll`, and `filepath.SkipDir` from a file directly in the
  directory that's walked. filepath's own returns none, and nor does afero's `WalkDir`. So `FS.Walk` calls afero's and drops those two.
- `os.Root` replaces no directory by renaming, an empty one included, and refuses one renamed to its own name. So the memory driver does
  the same, where the spec lets a driver choose.
- `os.Root` fails to remove everything under a name that's under a file, since a parent isn't a directory. Nothing can be there, and the
  spec has removing what isn't there succeed, so `FS.RemoveAll` looks at the parents as `Exists` does and then returns no error.
- `MemMapFs` takes more that a disk refuses than Decision 6 had. Its table now has the whole list.

The suite then ran over both drivers, as they are and opened a second time, on macOS and Linux, and found nothing more. To see whether
the table is complete, 6,000 runs of 60 random calls each went to a local and a memory disk side by side. They found the directory renamed
to its own name. What's left are differences the spec makes no promise about: which error creating something under a file gets, whether
the process's user may ignore a file's permissions, and what a directory that's open lists once what's in it has changed. They also
differed in the error for looking up a name under a file, which the spec does make a promise about, and which the third review had
corrected. The wrapper is about half as much code as the storage it corrects, so Decision 6 stands.

Building the module settled what the decisions leave open:

- Looking at the parents, `Exists` and `DirExists` answer no for one that isn't there, as for one that's a file: nothing can be under it
  either.
- `Chmod` passes its mode on whole. Only a new file's mode is cut, and dropping a bit someone asked for would report work that wasn't done.
- `Glob` returns names as a driver has them, relative to the root and cleaned, and sorted as a whole. It checks each element of the pattern
  before it asks the driver anything, so a malformed one fails whatever is on the disk.
- `TempDir` takes a pattern as `TempFile` does, where afero's takes a prefix. A pattern with a slash is refused, as the os package's is. A
  driver that says of every name that it's taken is asked ten times.
- `IsEmpty` reads one name and not the whole listing, and takes only `io.EOF` itself for its end, since a loss can wrap it.
- A disk's `Name` is the name it was declared under.
- While the app runs, from the first disk's opening until the last has closed, asking for a disk nothing had asked for fails with
  `ErrStarted`. After a start that failed, or a stop, it can be asked for again.
- The tests of `helpers.go` are in `helpers_test.go`, where a package's shared test helpers usually are, so those are in
  `plumbing_test.go`.

The first review of tier 1 found three things, each with a test that failed before its fix:

- The README's recipe for a file others read wrote it with `TempFile`, whose mode is 0600, and renaming keeps the new file's mode. So a feed
  that anyone could read became its owner's alone, and a rename that failed left the temporary file behind. The recipe now writes with
  `WriteFile`, the mode the file is meant to have and a random name of its own, and removes what it wrote when either step fails. A test on
  the local driver runs the same code. The modes `TempFile`, `TempDir` and `WriteReader` create with are documented.
- One symbolic link the disk can't follow, as it leads out, leads to itself or is absolute, makes `Glob` fail for everything beside it. A
  change that left out what's past such a link was made, and taken back in the second review.
- `IsEmpty` called a directory empty when its last entry came with `io.EOF`, and returned true beside a listing's error. It now goes by the
  entry first. The contract says that `io.EOF` comes by itself, as it does from `os`, since a caller that stops at it would miss what came
  with it. The suite fails a driver whose last entries come with it.

The second review found two things:

- Leaving out what's past a link the disk can't follow made `Glob` take a failure for nothing there, which the spec rules out. An inbox
  that's itself a link out of the root matched no files and gave no error, where listing it fails. So did a link to a stale network mount,
  whose `Stat` fails with an I/O error. An app that polls either would see an empty inbox for ever. Telling a link that leads nowhere from
  one that failed takes the reason, and `os.Root`'s error for a name that leads out is unexported. So `Glob` is as it was: it leaves out
  what isn't there, a link with no target and a name under a file among it, and fails for everything else, with an error that names what
  failed. What that costs is documented: a pattern that has to look past one such link, or inside a directory the user may not read, fails.
  The top of an ext4 volume has one, `lost+found`, so the README says to put a disk's root below it.
- One driver given to `New` under two names was opened twice at once, which is a data race in `Local`, and only one of its roots was closed.
  `Params.Drivers` now says that each disk needs a driver of its own. Nothing checks it. Under fx, our drivers' factories build one for
  each disk.

The third review found two mistakes in the local driver's errors, and two in what's documented:

- `os.Root`'s `MkdirAll` answers `EEXIST` for a file where a directory should be. So `SafeWriteReader` under a file failed with
  `fs.ErrExist`, which a caller takes for the file being stored already. The local driver now gives `ENOTDIR`, as the memory driver does
  and the os package's own `MkdirAll`.
- A name under a file gave `ENOTDIR` from every lookup on the local driver, where the spec has what isn't there match `fs.ErrNotExist`, and
  the memory driver and OpenSSH have it so. An app that answers 404 for it in a test would have answered 500 on a disk. The local driver
  now gives `ENOENT` for opening without creating, describing, changing, removing and renaming such a name. A rename's `ENOTDIR` can also be
  for the new name, or for a directory over a file, so the old name is looked up before it's translated. Creating something under a file
  keeps the system's error.
- Both are in `Driver`'s contract, and the suite checks each call. The 6,000 runs, now comparing which calls say that something is there or
  isn't, find the drivers alike on every lookup. A server needn't be as helpful as OpenSSH: `pkg/sftp`'s own answers a bare failure for a
  name under a file, so the SFTP driver has to look at the parents before it passes one on.
- `Glob`'s documentation said that a wildcard that reaches a link the disk can't follow fails. It's looking past one that fails: the last
  element only lists it. And only creating something cuts a mode to its permissions: `Chmod` passes all of it on, which is now said.

The fourth review found three gaps in what's documented, and nothing in the code:

- `Driver`'s contract had removing a name where nothing is fail, and left out that `RemoveAll` doesn't, so a driver that kept it as written
  broke `FS.RemoveAll`. The contract now has both. For a name under a file `os.Root`'s does fail, and `FS.RemoveAll` sees to that, so a
  driver may.
- `FS.Walk` visits a directory it can't read twice, first without an error and then with it, as afero's does and filepath's `WalkDir`, where
  `filepath.Walk` visits it once. The godoc and the README say so, and a test shows it.
- The godoc's contract and the README's each had promises that the other lacked. Both now have all of them: that no name leads outside the
  root, which afero's `BasePathFs` doesn't keep, what a file, an appended write and a directory opened as a file do, and that a link is
  removed rather than what it leads to.

Writing the suite settled what Decision 8 leaves open:

- Each function and wrapper of `io` is used twice, on a disk's file and on the same bytes in memory, and the two have to give the same bytes,
  number and error, and leave the same to read. Errors are compared with `==`, as callers of `io` do, so a driver that wraps `io.EOF` fails.
  Only an error of the suite's own reader or writer may be wrapped. Each is used from the file's start and from further in, past its end, and
  with a reader or a writer that fails.
- A broken driver is one of ours with a call changed, and each case has one that fails it and at most two others. The suite runs over them
  in a process of its own, as dialertest's does over broken backends, and the test reads there which cases failed, and that each driver was
  closed as often as it was opened.
- One fault of afero's own SFTP driver got past the suite at first: it sets a file's mode each time it opens one. Opening a file that's there
  now has to leave its mode, and both contracts say so. They also say that whoever has a file open that's replaced goes on reading it, which
  the spec has and the suite checked already.
- Whether an owner was changed is read from what `Sys` returns, by the field names `syscall.Stat_t` and `pkg/sftp` have. A user who may not
  change owners, and a driver that doesn't tell them, leave it unchecked, and the output says so.

The first review of tier 2 found six broken drivers the suite passed, and four good ones it failed. Each is now one of the suite's own tests.
What it let through:

- A file that's there was opened with `O_TRUNC` or without `O_CREATE`, and never with `O_CREATE` alone, which has to leave what it holds.
- A listing read in parts was put together and compared, whatever the size of its parts. None may hold more than it was asked for.
- A driver that removes a file before it renames another over it was seen only when it slept in between. One goroutine now reads the file
  and two ask whether it's there. It's replaced 20 times with each of them looking in between, and then for half a second as fast as it
  goes, in files that are quickly written. That caught it 20 times in 20 on two processors or more, with and without `-race`. On one
  processor it's seen by chance, as only the scheduler can show what's between two calls that don't wait.
- An offset write to a file opened for appending may fail, and one that reports success has to be there. A write to a file opened to read
  has to fail, in each of the three ways to write.
- `Chmod` was checked with permissions alone. A directory is now given the sticky bit too, which a driver may say isn't supported. It's a
  directory since a system can keep the bit on a file for its administrator.

What it failed wrongly:

- The 5s were a step's, such as reading a file to its end, and a driver that takes a millisecond a call needs thousands of calls for some. Now
  the suite watches each call to the driver, its filesystem and its files, and a step has a minute, which is there for a step that never
  ends though each call returns. Files that are read a byte at a time are 300 bytes. A driver that takes 10ms a call passes, in about two
  minutes. Past the end of its patience the suite refuses every later call but the ones that close, so what it left behind ends.
- A filesystem can have `SymlinkIfPossible` and be unable to link, as several of afero's own have over one that can't. An error matching
  `afero.ErrNoSymlink` or `errors.ErrUnsupported` skips the case, and says so.
- A file was read by name before the one it was written through was closed, and an open file's `Stat` had to follow a write. Neither is in
  the contract, and storage that stores a file when it's closed has neither. The suite closes before it reads by name.
- Cutting a file short and extending one are supported apart, and so are writing within a file and past its end.

It also found that the contracts said nothing of the renames the suite refuses, which both now name, and that a pipe's writer was left
waiting when what it's copied to failed.

The second review of tier 2 found five more broken drivers the suite passed, a good one it crashed on, and three faults of its own:

- `New` handed out a disk under the suite's watch, so an app's test that read more than its limit got "the file never ends". It now builds its
  own, and the two share only what builds a disk.
- A file that a case had closed was closed again at the end, which `io.Closer` leaves undefined. The watch now passes on the first `Close`
  alone.
- Once a call hung, it was held against closing the disk too. Giving up now forgets what's under way, so closing has 5s and a message of its
  own.
- Only `Read` counted towards a file that never ends. `ReadAt`, `WriteTo` and each way of listing do as well, by what they give, and by giving
  nothing 100 times in a row, which is as often as `bufio` takes it. `WriteTo` writes to the suite's own writer, which fails past the limit.
- A file's own `ReadDir` is read in parts as the other two are. The checks of a rename to its own name and to under a file are as the review
  asked.
- The flags are checked as a table and no longer one by one: each mix that says what happens to a file, and `Open` and `Create`, on a free
  name and on a file that's there, against what a few lines of arithmetic say it should hold. A mix where POSIX leaves it open, `O_TRUNC` or
  `O_APPEND` on a file opened only to read, isn't asked.

Going through the flags, both of afero's interfaces and the contract then gave these, each with a broken driver of its own:

- Reading: `ReadAt` called from several goroutines at once on one file, as `io` allows, one that moves the position, one before the start, a
  megabyte in one call, and a file opened only to write that reads as an empty one.
- Writing: `WriteAt` called at once, before the start, or on a file opened only to write, a megabyte in one call, the position counting what
  was written, seeking past the end to write there, and a copy to a file opened only to read.
- Cutting: to nothing, to less, of a file opened only to write, the position after it, and what was cut staying gone once it's extended.
- Names: with spaces, a line break, and bytes that aren't UTF-8, which a system may refuse and a driver may not change, and the name that
  `Stat` gives.
- Modes: `MkdirAll` and `O_TRUNC` leave that of what's there, a renamed file keeps its own, and a directory's mode, times and owners change
  too. A file's two times are now different, since a driver that mixed them up passed.
- Trees: 1,100 files in one directory, as S3 lists and removes a thousand at a time, `Remove` of a link to a directory, a write to a
  directory, and `MkdirAll` from ten callers at once.
- Listings: asked for no number of entries, one that `Stat` differs from, a file listed as an empty directory, and a link that leads nowhere.
- Errors: what's refused for a directory that's there doesn't match `fs.ErrNotExist`.
- Opening: a driver closed on a context that has ended opens again.

Not checked, and why: two appends at the very same moment, since Decision 7 has servers that can't keep them apart, and the README leaves it
to the driver's tests; a second `Close` and any use after the first, which `io` leaves open; and an owner of -1 or a zero time, which mean
"leave it" to the os package and aren't in the contract.

Three of the broken drivers need two calls to meet: reads and writes at offsets, and `MkdirAll`. Each was caught 10 times in 10 on 12, 4 and 2
processors, with and without `-race`. In the module's own tests they give way in between, as a driver that waits for a server does, because
about a hundred broken drivers run side by side there.

The third review of tier 2 found six more broken drivers the suite passed or crashed on, and three places where it failed a good one:

- A listing that holds `.`, as one straight from an SFTP server does, had a walk go down for ever and ended the test process with its stack.
  A walk now fails its case once it has visited twice as many names as the largest directory has.
- Directories whose names would match another as a pattern, with `_`, `%`, `*` or `[`, are listed, renamed and removed beside that one, which
  has to stay as it is.
- The directory of 1,100 files is renamed too, and has all of them after.
- Ten callers at one name hardly ever met in a storage that takes no time, so one that looks and then creates passed each time. Three now go
  from name to name together, for 50ms each with `O_EXCL`, `Mkdir` and `SafeWriteReader`, and wait for each other before each name. Each way
  was caught 40 times in 40 on 12, 4 and 2 processors, with and without `-race`. In the module's own tests the two broken drivers for it give
  way too, for the same reason as the three above.
- A file opened with `O_TRUNC`, `Create` or `WriteFile` with no data, and closed without a write, is empty.
- What's in a renamed directory keeps its modes.
- A directory made on Linux in one with the setgid bit gets that bit from the system, so the suite leaves it out of what a new one may have.
  Changing owners gives `EINVAL` in a user namespace that has no such IDs, which leaves them unchecked, and the output says so.
- Removing 1,100 files is one call, and had 5s. What's done to that directory now has as long as a step, a minute.

The review had the case over `testing/fstest` taken out, since conforming to `io/fs` is a non-goal here. What only it checked moved to the
case on what's known of a file: `Stat` and a listing are compared for a file and a directory, before and after their modes and times change.

The spec now has what the contracts had gained, and the contracts say what it does. A file that's opened only to write refuses a read, where
the suite took one that read truly. The name that `Stat` gives the root is no longer asked for: the spec has nothing of it.

The fourth review of tier 2 found two good drivers the suite failed, one leak, and three places where the documents said more or less than
what holds:

- A driver that serves one call at a time, at 10ms each, ran out of the minute in a step of 5,700 calls. No step now asks more than about 800
  of it, which take 8s: reading one file ten times at once has 30 bytes to read, the 1,100 files are written a hundred at a time, and three
  goroutines share one open file for 20ms, or for 20 calls each, where ten made 200 each. A driver whose calls at offsets take turns is still
  caught: 40 times in 40 with `-race`, and on four processors without it, and at least 98 in 100 on two.
- A driver that stores what's appended once the file is closed failed, though what's found before closing isn't asked for. The two files that
  append are still opened together, and the first is now closed before the second writes, which still catches an offset taken at opening.
- What opened once the suite had given up on it, a driver or a file, stayed open. It's closed as it opens, by the call nobody waits for.
- No contract said that a part of a listing is never empty without an error, which the suite asks for and `os.File` keeps. Both do now.
- Both contracts had `O_TRUNC` empty any file that's there. It's one that's opened to write: on others the memory driver ignores it, as POSIX
  lets it.
- The suite's README and godoc had it try each mix of flags. They now say which: `O_EXCL` beside `O_CREATE`, and `O_TRUNC` and `O_APPEND` on
  files opened to write.

Building the SFTP driver found Decision 7's list of answers right, and these beside it, each now a test:

- OpenSSH says that there's no such file when a directory is renamed over a file, and for anything done to a file it wasn't opened for. So a
  rename that's refused looks for both names, and the driver itself refuses a write to a file opened to read, and a read of one opened to
  write, which also saves the round trip.
- `pkg/sftp`'s `RemoveAll` fails with "not there" when something in the tree goes meanwhile, which would have read as done with the rest
  still there, and its `MkdirAll` makes the root when that has gone. The driver has its own of both, from the client's single calls. A
  listing of `pkg/sftp`'s leaves out `.` and `..` already.
- The text of a server's refusal can hold its own path for a file, as `pkg/sftp`'s server's does. It's passed on only when there's no slash in
  it, and otherwise the error has the answer's code.
- Connecting again can fail because a key or a known hosts file is gone, with an error that matches `fs.ErrNotExist`. A call would have taken
  that for its own file, so only its text is passed on. It doesn't match `ErrConnectionLost` either, since nothing was sent.
- A name with a NUL byte never comes: `FS` refuses it. OpenSSH ends the session over a request of more than 256 KiB too, so the driver
  refuses a path of more than 4,096 bytes, which is as long as one can be on Linux.
- The moment between a server's ending a connection and the disk's hearing of it can't be closed. A call that starts in it fails as lost, and
  the next connects again. An idle session that ended earlier costs nobody anything.

Reading had more to it than the prototype:

- `pkg/sftp` sends many requests at once and takes a short answer to one for the file's end, which cut a file short on a server that
  answers less than it's asked for. So a read that ends short goes on from the end of the short part, and only the server's own word is
  the end. That's one more round trip for a large read that ends short. The suite also runs over a server that answers 1,000 bytes at
  most.
- `Read` and `ReadAt` each hold what they read ahead, and share the 1 MiB a file may hold. A single read of more than that has no more on
  the way at once either, where `pkg/sftp` would have 2 MiB.
- Any write through the same file is counted, before and after, and what was read ahead is good only for the count it was asked at. So a
  read that's on the way while a write is leaves nothing stale behind for the next one.
- `Seek` sends nothing unless it's from the end, so it looks for itself whether the file is closed or its connection lost.
- With 10ms each way, 1 MiB took 0.13s to 0.2s whichever function read it, under the race detector.

Task 6.1 ran an app with two disks behind an HTTP handler, changing only `driver` in its config. 100 MiB went up through the handler, was
listed, and came down again with `http.ServeContent`, whole and as a range, and the other disk kept its checksum. A missing file gave 404 on
each:

| Driver | Upload | Download | Same checksum |
|---|---|---|---|
| local | 0.1s | under 0.1s | yes |
| memory | 0.1s | under 0.1s | yes |
| sftp, OpenSSH in a container | 1.1s | 2.0s | yes |

The first review of tier 3 found eleven faults. Each that's in the code has a test that failed before its fix:

- `WriteTo` is gone, which departs from Decision 7. `pkg/sftp`'s holds its file's lock for the whole copy, the writes included, and every
  other method needs that lock. So a copy from one part of a file to another never ended, nor did one whose writer used the file, and
  closing a file whose reader had gone away waited for ever. Not even losing the connection ended them, as they waited for each other.
  `io.Copy` now reads ahead like everything else. Over 20ms, 8 MiB take 0.37s where they took 0.23s, and the spec allows a second. 64 MiB
  take 2.0s where they took 1.4s. With no delay there's no difference.
- With it went the option to look the size up by handle, which decided nothing else: a file's own `Stat`, and a seek from its end, always
  go by handle, and a test has both on a file whose name has gone. The limit on requests at once stays, as it also holds for one large
  read.
- It had also asked a server that answers 16 KiB at most for 68 times what the file held, as each short answer started the whole window
  again. Reading ahead asks for 2.7 times as much, and a test holds it to three. Such a server is slow either way: 4 MiB take 5s over
  20ms.
- `Seek` dropped what was held even when it moved within it. `archive/tar` seeks past each entry, so listing 200 entries of 1 KiB took
  4.8s, and takes 0.13s now that moving forward within what's held keeps the rest. Any other seek still drops it.
- `Remove` of a link that leads nowhere said that nothing was there when the server had only refused, and `RemoveAll` took that for done:
  `pkg/sftp` goes by what the link leads to. So "nothing is there" counts only once the name can't be read as a link.
- `RemoveAll` of a link to a directory emptied the directory on ProFTPD, which describes such a link as what it leads to. It now asks for
  the name to be removed first, as `os.RemoveAll` does, and goes into what's refused only when that can't be read as a link and is a
  directory. Inside, it goes by the listing, which has links as links there too. That's four more requests for a directory that holds
  something and two more where nothing is, and one fewer for a file.
- A part of a listing had room behind it for the entries still to come, so appending to it wrote over them. It's clipped.
- `pkg/sftp` cuts a time to 32 bits of seconds, so a zero one became 2042, and 1960 became 2096. A zero time now leaves that one as it is,
  to the second. The protocol sends both times or neither, so the one that's left alone is looked up first and sent back. What can't be
  sent fails as unsupported, before anything is.
- A file whose end fell where what was read ahead did kept up to 32 KiB after `io.EOF`. Nothing is held then, whichever way it's read.
- A server's text with a backslash in it may hold a path as well, and isn't passed on.
- `filesystem/README.md` named no driver module, and names this one.

The second review of tier 3 found six things. Each that changes what a call does has a test that failed before its fix:

- Walking a tree on ProFTPD went into directories that links lead to, and again and again into one above, since the driver passed on what
  the server says of a link. What's said to be a directory is now read as a link before it's taken for one. That's one more request for
  each directory in a walk, and none for anything else. `RemoveAll` goes by the same. Inside a directory it still goes by the listing,
  which has links as links on every server tried.
- `Read` and `ReadAt` share the 1 MiB a file may hold, and the one that had used it up kept it. A scan of a file whose first 3 MiB had
  been read at offsets took about 6s for 1 MiB over 20ms, 4 KiB at a time, and now takes 0.13s. Whichever needs more has the other come down
  to half, keeping what's next of what it had read, unless that one is waiting for the server at that moment. Neither takes the last 32
  KiB, which the other can have whenever it starts, so a file read one way asks for 992 KiB at most.
- Having both come down to half by themselves was tried and left out. Two copies at once were done in 0.51s where they now take 0.63s, but
  one beside something the other had left took 0.48s where it now takes 0.34s, and that's the common one.
- A server without OpenSSH's rename that refused one for another reason, such as no permission, had the error say "unsupported". Only an
  answer that says no more than that it failed does now.
- Reading and writing no bytes returned no error on a file that was closed or lost. They now look first, as `Seek` does, and so does a
  copy to it, before it takes anything from its source. What had arrived before a loss is still given out first. `io.Copy` from an empty
  `strings.Reader` never reaches the file, which is so for an `os.File` too.
- Three errors were variables of the package without being exported. Two are now made where they're returned. The third, for a link the
  server won't remove, is the bare refusal that `pkg/sftp` keeps to itself.
- The README names the suite as the way to see what another server keeps, and `O_EXCL` as what to use on ProFTPD in place of `Mkdir`: of
  ten callers creating each of 200 files at once, one was first each time.

The third review of tier 3 found five things. Each in the code has a test that failed before its fix:

- `RemoveAll` returned the server's first refusal when another caller had removed the rest of the directory by the time the driver looked,
  which the second review's change had brought in. It's gone, so there's no error. A link that the server won't remove still fails, and is
  told apart by being read as one.
- Whoever lost an exclusive create to a file that was removed before the driver looked got the server's bare refusal, which an app that
  waits for `fs.ErrExist` gives up on. Nothing is there then, so the driver asks again, for a directory too. Six callers that created and
  removed one lock file as fast as they could had 9,983 such errors in 6s. Asking twice left 825, three times 92, and five times one at
  most. A server that's out of room answers the same, so five is the most.
- It isn't a promise for a directory that's removed within a round trip. Of the answers that six callers of `Mkdir` got who did so, one in
  20 was still a bare refusal with no delay, and one in three over 2ms. Once a directory stayed for longer than a round trip there were
  none, and for files there were none over 2ms however soon they went.
- A file read to its known length, as `http.ServeContent` and `io.CopyN` do, kept its buffer until it was closed, since nobody read on to
  `io.EOF`. The buffer now goes with the last of what it held, if the server had said that the file ends there. The next read gives
  `io.EOF` without asking.
- A server without OpenSSH's rename may answer with "file already exists", a status of later versions of the protocol. It's taken as the
  bare refusal is, for creating something as well. Asked directly, ProFTPD 1.3.9g answers a plain rename over a file with it, and Apache
  MINA SSHD 2.21.0 a plain rename, a `Mkdir` and an exclusive create.
- `ssh/sshclient/README.md` read as if `pkg/sftp`'s sessions ran a command, and names x/crypto's client now.

The fourth review of tier 3 found two faults in the code and one in a test:

- A buffer that was let go of stayed in memory, since an empty slice of it was kept, and so did the old one while a larger one was being
  filled. Thirty files of 3 MiB, read to their length and left open, kept 30 MiB that wasn't counted. A test now has weak pointers to a
  file's buffers, and after a collection what's still there is what's counted. Nothing that runs beside it can change that.
- Opening a named pipe to read held up everyone on the disk. OpenSSH answers one request at a time, and waits in that one until somebody
  writes to the pipe, while it goes on answering keepalives. The driver has asked what the name is by then, so the call fails as
  unsupported and no open is sent. Nothing else is refused, and nothing more is asked. Opening one to write isn't looked at, since that
  would cost every upload a request, so it still holds up the disk until somebody reads from the pipe.
- The test of both ways of reading at once went by time, and allowed more than the fault it was for would take. It now goes by how many
  requests each has on the way at once, which is one when both are held to 32 KiB.

The fifth review of tier 3 found one fault in the code, and two in what's documented:

- rclone's SFTP server answers a read of a file that's open to write as well with the status OK and no data. The driver took that for a
  part and asked again without end. A larger read was worse: `pkg/sftp` takes such an answer for a whole part, so one read of 1 MiB gave 1
  MiB of zeros and no error. Each part of a buffer that's filled by several requests is now marked first, and one that still has its mark
  is asked for by itself. A read that gets neither data nor an error fails, saying so, after what came before it. It's neither an end nor
  a loss, and the connection stays. A file with the same bytes as the mark costs a request more, and is read right.
- What's asked for a part at a time now gets further with each answer or returns, so nothing in the driver goes on without progress. Two
  loops outside it can. `pkg/sftp` asks again when a server answers a read with data of no length, or a listing with no names, which no
  server tried does. A copy to a file goes on for as long as its source gives nothing and no error, as `io.Copy` does.
- `Driver`'s godoc said that no call is sent twice, which the third review's change had made untrue of a refused create. It says what was
  meant, that none is sent again after a loss.
- `docs/filesystem.md` said more of links than the code does. What's described as a directory is read as a link first, and what's inside a
  directory goes by its listing.
- The README passes on what `pkg/sftp` says of AWS Transfer, which wasn't tried: that it doesn't open a file to read and write at once, as
  `Create` and `TempFile` ask.

The sixth review of tier 3 found four small things. Each in the code has a test that failed before its fix:

- `MkdirAll` said that something was there when a parent is a link that leads nowhere, which the third review's change had brought in.
  Whoever stores a file once, and makes its parents first, would have taken the file for stored. It's `ENOTDIR` now, as for a parent
  that's a file. The local driver says the same of the link itself. For a name under it, it makes the directory that the link names, which
  an SFTP server can't be asked for.
- `Sync` of a lost file was unsupported on a server without the extension, where `pkg/sftp` sends nothing, and the loss went unsaid. So
  did whatever else was refused before it was sent: reading a file opened to write, an offset before the start, listing a file, and all
  that a directory refuses. A call that sends nothing now looks first whether the file is closed or lost, and a test has every method do
  so, with the extension and without.
- `os.O_SYNC` was left out without a word, as `pkg/sftp` does with a flag it doesn't know, and a write returned before it was on disk. The
  protocol has nothing for it, so opening fails as unsupported, and nothing is sent. Syncing after each write instead would cost a round
  trip more for each, and would only work on servers with the extension.
- The time that `Chtimes` leaves alone is sent back in whole seconds, so it loses its fraction. The README and the godoc say so.

The seventh review of tier 3 found four faults in the code, each with a test that failed before its fix, and three gaps in the texts:

- Reading ahead ended healthy connections on a slow link. What's on the way comes before a keepalive's answer, and with an interval of 1s
  a download failed within 5s at 200 and at 500 KiB/s, each time it was tried. Each part that's read ahead is now timed. A file asks for
  twice as much only when the last part came within a quarter of the interval, and for half as much otherwise, down to 32 KiB. What other
  files put on the link shows in that time as well. The same downloads now run at 94% of the link's rate or better, one file and four, and
  over 20ms nothing changed.
- A read into the caller's own buffer isn't held back, `ReadFile`'s included, since that would cost one on a quick link several round
  trips. The README says what link needs a longer interval for it.
- A root that's a symbolic link, as a path to the current release often is, was described as a link, so `Walk` visited that and nothing
  else, without an error. The root is the directory it leads to now. The suite's second server has its root behind a link, and nothing
  else took it for one.
- A refusal had each parent of the name looked at in turn, and a name could have 16,000 of them, one round trip each on the connection
  that everyone shares. Whatever a directory is in is one, so the first parent that isn't is found by halves, in 11 requests at most.
  `MkdirAll` looked at them the same way, and does as much now.
- `Mkdir` of the root made it again once it had gone, and opening it with `O_CREATE` put a file there. Both fail as the local driver's do,
  and send nothing.
- The README says which calls wait for two attempts against a silent server, and which ways of opening a named pipe aren't caught.
  `docs/filesystem.md` no longer counts the suite's drivers.

Two more were fixed before the archive, each with tests that failed before:

- `RemoveAll` stopped at the first thing it couldn't remove, and left what was listed after it. The local driver removes all it can. This
  one does now as well, at every depth, and returns the first error there was. A directory that still holds something isn't asked for
  again. A lost connection ends it at once, and is the error, whatever was refused before.
- A server that answered OK where attributes or a handle were due made the driver panic, and at startup in a goroutine that an app can't
  recover from. `pkg/sftp` returns no error for such an answer, and nothing that can be used. Its client and its file now each have a type
  of the driver's around them, whose methods check what comes back, so no call can go without. The error says what was missing. It's no
  loss, no end and not "nothing is there", and the connection stays. A link whose target is missing from the answer is neither a link nor
  a directory, so the call fails. `pkg/sftp`'s own `Remove` looks at such an answer unchecked and panics, which is caught there.
- A listing that's answered with OK can't be told from one that has ended, because `pkg/sftp` returns the same for both. The directory
  then looks empty to whoever lists it. Removing it fails, since the server won't remove what holds something, and nothing in it is lost.
  One that's opened with OK and no handle fails, since the server has nothing to list.

The suite also ran by hand over ProFTPD 1.3.9g and asyncssh 2.21.1, and passed 36 and 34 of its 37 cases. What's left is theirs. ProFTPD
reports a directory made over something as done. asyncssh opens a file to write only when it's asked to read one it creates exclusively,
answers a refused change of owner with a bare failure, and takes the two names of a new link in the other order, which only tests send. The
module's own tests run the suite over a server that describes links as ProFTPD does, lacks OpenSSH's rename and answers 1,000 bytes at most.
