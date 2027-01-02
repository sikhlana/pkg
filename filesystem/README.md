# filesystem

Gives an app named disks to keep files on, each on a driver its operator chooses among those the code lists: a directory, the process's memory, or one of the app's own over any afero backend. A disk is an afero.Fs with afero's functions as methods, and gives names and mistakes the same meaning whichever driver is beneath it.

## Configuration

The code declares the disks, with ProvideDisk, and lists the drivers they may be on: ProvideLocal, ProvideMemory, a driver module, such as [ssh/sshfilesystem](../ssh/sshfilesystem/README.md), or one of the app's own. filesystem registers no driver of its own accord. Operator config is keyed by disk under the app's filesystem section: each entry picks its disk's driver and holds a section per driver, under the driver's name. The app's Config type is filesystem.Config over its own struct of driver sections, one field per driver it lists besides local that takes one, tagged with the driver's name and marked `validate:"-"`; the local driver's section is always there.

| Field | Type | Description |
|-------|------|-------------|
| disk | DiskConfig | A declared disk's entry, keyed by the disk's name. A key naming no declared disk fails startup with ErrUndeclared, naming the key and the declared disks. A declared disk with no entry behaves as one whose entry is empty, so an app that lists only the memory driver needs no filesystem config. |
| disk.driver | string | The driver the disk is on, among those listed: unset, the only one; with several, it's required, and startup fails with ErrChoiceRequired; naming none of them, with ErrUndeclared; with none listed, with ErrNothingDeclared. Each error names the key and the drivers. Every declared disk resolves as the app starts, used or not. |
| disk.local.root | string | The directory the files of a disk on the local driver are in. Required. It has to be there as the app starts, and is never created, so a volume that isn't mounted is noticed. One with no leading slash is relative to the directory the app runs in. |
| disk.(driver name) | the driver's section | The disk's section for each driver the app's struct names, such as uploads.bucket. A section under a name the app's struct doesn't name fails at load as an unknown key. |

```go
type DiskDrivers struct {
	Bucket BucketConfig `mapstructure:"bucket" validate:"-"`
}

type AppConfig struct {
	Filesystem filesystem.Config[DiskDrivers] `mapstructure:"filesystem"`
}
```

```yaml
filesystem:
  uploads:
    driver: bucket
    bucket:
      name: example-uploads
    local:
      root: /tmp/uploads   # unused while driver is bucket
  reports:
    driver: local
    local:
      root: /var/lib/app/reports
```

**Name a disk after what it keeps**, such as uploads or reports, not after where that is. Environments then differ by driver alone, each keeping the same sections: only the section of the driver a disk resolves to is checked, once something asks for the disk, and a problem there fails whatever asked, under its full key, such as filesystem.reports.local.root.

**An entry has to be in the config file, or in the app's defaults, before the environment can fill it.** An empty one will do: with `uploads:` in the file, `MY_SVC_FILESYSTEM_UPLOADS_DRIVER` sets the rest. Without it, that variable is ignored.

**An app whose commands share one config file** declares, in each command, every disk the file names, and lists every driver they name. A command needn't use them all: a disk nothing asks for is never opened.

Names, of disks and drivers alike, are lowercase letters, digits, - and _; any other fails startup with ErrInvalidName. Each field of the app's driver sections must be keyed by a registered driver's name, or startup fails with ErrUndeclared, and typed as that driver's section, or it fails with ErrInvalidBuild. A driver the struct has no field for gets a zero section. Errors call the section filesystem, whatever the app calls it.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides Disks over the declared disks, each on the driver its entry resolves to. Registers no driver. Checks the filesystem section's keys, the app's driver sections and every disk's driver as the app is built, whether or not anything asks for a disk. |
| Config | filesystem's operator config, generic over the app's struct of driver sections: each declared disk's DiskConfig, by name. |
| DiskConfig | One disk's entry. |
| DiskConfig.Driver | The driver the disk is on. |
| DiskConfig.Local | The disk's section for the local driver. |
| DiskConfig.Drivers | The app's driver sections, squashed beside the other two. |
| LocalConfig | The local driver's section: Root. |
| LocalConfig.Root | The directory the disk's files are in. |
| ProvideDisk | Declares a disk by name, so operator config may configure it and Disks hands it out. Fails startup with ErrInvalidName for a name breaking the rule, and ErrDuplicateDisk for one declared twice. |
| ProvideConfig | Gives Module the app's Config from a constructor taking anything fx can supply. A constructor returning anything else, or a Config whose sections aren't a struct, fails startup with ErrInvalidBuild, and so does one whose own inputs are missing, with fx's error. Without it, every entry is empty. |
| ProvideDriver | Registers a driver by name. Its constructor, taking anything fx can supply, returns a factory that builds one disk's driver from the disk's name and its section, of the driver's own type, and checks that section. The factory runs once for each disk something asks for. Fails startup with ErrInvalidName, ErrDuplicateDriver, or ErrInvalidBuild for a constructor of another shape or the name local, which ProvideLocal keeps. Takes fx annotations for the constructor's inputs; one that tags the result fails startup. |
| ProvideLocal | Registers Local as the driver local, over each disk's local section. |
| ProvideMemory | Registers Memory as the driver memory. It takes no settings; its section is an empty struct. |
| Disks | Hands out the disks by name and owns their drivers. Opens those asked for as the app starts, all at once, and closes them as it stops. When one fails to open, startup fails, naming it, and those that opened are closed. Opens them again when the app starts again. Safe for concurrent use. |
| Disks.Disk | Returns the disk of a name, the same one for every call, building its driver the first time and opening nothing. Fails with ErrInvalidName, with ErrUndeclared for a disk no code declares, with each problem in the disk's section, under its key, and with ErrStarted while the app runs for a disk nothing had asked for. |
| New | Returns Disks over the given drivers, opening nothing until the lifecycle starts, for an app without fx. Fails with ErrInvalidName for each name that breaks the rule. |
| Params | New's input, a plain struct filled by hand. |
| Params.Lifecycle | Opens the disks in use when it starts, and closes them when it stops. |
| Params.Drivers | The disks' drivers, by the disks' names, each built and not opened. Each disk needs a driver of its own: one given under two names would be opened twice at once. |
| FS | A disk: an afero.Fs and afero.Lstater, with afero's functions as methods. Safe for concurrent use; a file it opens needs the care an os.File does. Every call fails with ErrNotStarted while the disk isn't open. |
| FS.Name | Returns the disk's name. |
| FS.Create | Creates a file, or empties the one that's there, and opens it to read and write. |
| FS.Open | Opens a file or a directory to read. |
| FS.OpenFile | Opens a file with the os package's flags. Takes the permission bits of the mode for a file it creates and ignores the rest. |
| FS.Mkdir | Creates a directory. Fails with fs.ErrExist when something is there. |
| FS.MkdirAll | Creates a directory and every missing parent. Does nothing when it's there. |
| FS.Remove | Removes a file, or an empty directory. |
| FS.RemoveAll | Removes a file or a directory and everything under it. Does nothing when nothing is there, and removes a symbolic link rather than what it leads to. |
| FS.Rename | Moves a file, or a directory with everything in it. Replaces a file with no moment at which neither is there, or fails as unsupported where the storage has no way to. Never replaces a directory that holds something. |
| FS.Stat | Describes a file or a directory, following a symbolic link. |
| FS.LstatIfPossible | Describes a symbolic link as itself on a driver that can tell one, and reports whether it was asked that way. |
| FS.Chmod | Changes a mode. The driver gets it whole, its setuid, setgid and sticky bits included, where creating something takes the permission bits alone. |
| FS.Chown | Changes the numeric user and group. |
| FS.Chtimes | Changes when a file was last accessed and modified. |
| FS.ReadFile | Returns what a file holds. |
| FS.WriteFile | Writes bytes to a file, creating it or replacing what it held. Fails when the parent directory isn't there. |
| FS.WriteReader | Writes what a reader gives to a file, creating it, with the mode 0666, and every missing parent, with 0777. Reports a file that couldn't be created, a read, a write or a close that failed. |
| FS.SafeWriteReader | Does the same for a file that isn't there yet, and fails with fs.ErrExist when something is. Of several callers at once, one succeeds. |
| FS.ReadDir | Describes everything in a directory, sorted by name. |
| FS.Exists | Reports whether something is there. A name under a file is one where nothing is. An error means that it couldn't be told. |
| FS.DirExists | Reports whether a directory is there, as Exists does. |
| FS.IsDir | Reports whether what's there is a directory. Fails when nothing is. |
| FS.IsEmpty | Reports whether a directory holds nothing, or a file no bytes. Fails when nothing is there. |
| FS.Walk | Visits a file, or a directory and everything under it, in name order, a symbolic link as itself. Visits a directory that can't be read twice, first without an error and then with it, where filepath.Walk does once. |
| FS.WalkDir | Does the same with an fs.DirEntry for each. |
| FS.Glob | Returns the names that match a pattern, as path.Match matches each element, sorted and relative to the root. Leaves out what isn't there. Fails for a directory that couldn't be read, a malformed pattern (path.ErrBadPattern) and one that leads above the root (fs.ErrInvalid). A pattern fails when it has to look inside a directory that can't be read, or past a symbolic link that can't be followed, whatever else it matches. A link whose target is missing counts as not there when it's looked past. The last element matches a link by its own name, wherever it leads. |
| FS.TempFile | Creates a file under a name nothing else has, in the directory given or the disk's root, and opens it. Its mode is 0600, for its owner alone. The name is the pattern with a random text for its last asterisk, or after it. |
| FS.TempDir | Creates a directory under a name chosen the same way, and returns the name. Its mode is 0700, for its owner alone. |
| Driver | Where a disk's files are, as described under Writing a driver. |
| Driver.Open | Returns the disk's filesystem, once its files are proved to be reachable. Called as the app starts, and again when it starts again. |
| Driver.Close | Releases what Open acquired, and ends every call still waiting. Called once after each Open that succeeded. |
| Local | The local driver: a directory, which no name and no symbolic link leads out of. |
| NewLocal | Returns a Local over a LocalConfig's directory, for New. |
| Local.Open | Opens the directory. Fails, naming it, when it isn't one that's there. |
| Local.Close | Closes the directory. A file still open stays usable until it's closed. |
| Memory | The memory driver: files in the process, apart from every other disk's, gone once the app stops. |
| NewMemory | Returns a Memory, for New. |
| Memory.Open | Returns an empty filesystem. |
| Memory.Close | Does nothing. |
| ErrInvalidName | A disk or driver name that's empty or holds a character other than a lowercase letter, a digit, - or _. fxwiring's sentinel, re-exported. |
| ErrUndeclared | A filesystem key or a name given to Disks.Disk that names no declared disk, a driver key naming no listed driver, or a driver section keyed by none. Names what there is. fxwiring's sentinel, re-exported. |
| ErrChoiceRequired | A disk with no driver and several listed. fxwiring's sentinel, re-exported. |
| ErrNothingDeclared | A disk with no driver listed at all. fxwiring's sentinel, re-exported. |
| ErrInvalidBuild | A driver constructor not returning a factory, a driver of the app's own named local, a ProvideConfig constructor not returning a Config, or a driver section of another type than its driver's. fxwiring's sentinel, re-exported. |
| ErrDuplicateDisk | A disk declared twice. Carries the name. |
| ErrDuplicateDriver | Two drivers registered under one name. Carries the name. |
| ErrStarted | A disk asked for while the app runs that nothing had asked for before. Carries the name. |
| ErrNotStarted | Any call to a disk before the app has started or after it has begun to stop, inside an fs.PathError. |

## Usage

### Standalone

Build Disks from a driver per name:

```go
disks, err := filesystem.New(filesystem.Params{
	Lifecycle: lc,
	Drivers: map[string]filesystem.Driver{
		"uploads": filesystem.NewMemory(),
		"reports": filesystem.NewLocal(filesystem.LocalConfig{Root: "/var/lib/app/reports"}),
	},
})
if err != nil {
	return err
}

reports, err := disks.Disk("reports")
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

may, err := reports.ReadFile("2027/may.csv")
```

`lc` is an `fx.Lifecycle` you start and stop yourself. Starting it opens the disks asked for by then, and stopping it closes them. In a test, pass `fxtest.NewLifecycle(t)`.

### With fx

List the Module, the disks and the drivers, and hand over the app's Config:

```go
fx.Options(
	filesystem.Module,
	filesystem.ProvideDisk("uploads"),
	filesystem.ProvideDisk("reports"),
	filesystem.ProvideLocal(),
	ProvideBucket(),
	filesystem.ProvideConfig(func(c AppConfig) filesystem.Config[DiskDrivers] { return c.Filesystem }),
)
```

What keeps files takes Disks and asks for its disk in its constructor, by the name the code declared:

```go
type Params struct {
	fx.In

	Disks     *filesystem.Disks
	Lifecycle fx.Lifecycle
}

func New(p Params) (*Service, error) {
	uploads, err := p.Disks.Disk("uploads")
	if err != nil {
		return nil, err
	}

	s := &Service{uploads: uploads}

	p.Lifecycle.Append(fx.StartStopHook(s.start, s.stop))

	return s, nil
}
```

Asking in the constructor is what puts the disk's life around the service's: it opens before the service's start hook runs, and closes once its stop hook has. The constructor itself is too early to read a file, and fails with ErrNotStarted. Read one that's needed from the start in the start hook:

```go
func (s *Service) start() error {
	template, err := s.uploads.ReadFile("templates/receipt.html")
	if err != nil {
		return err
	}

	s.receipt, err = s.parse(template)

	return err
}
```

#### Names

A name is slash-separated and relative to the disk's root. A leading slash, a doubled one and a `.` make no difference, and `.` and `/` are the root itself. A name that leads above the root fails with an error matching fs.ErrInvalid, rather than being read as another inside it, and so do an empty one and one with a NUL byte. Removing or renaming the root is refused the same way, so a directory name that came out empty never removes everything.

Errors match fs.ErrNotExist, fs.ErrExist and fs.ErrPermission, whichever driver the disk is on, and errors.ErrUnsupported for what its storage can't do.

#### Copying

A file is a reader, a writer and a seeker, at offsets too, so any function of io works on it as it is, and so does whatever else takes one: io.ReadAll, io.CopyN, io.TeeReader, io.NewSectionReader, bufio.Scanner, json.Decoder. io.Copy takes it between two disks, or from a request to one:

```go
file, err := uploads.Create("photo.jpg")
if err != nil {
	return err
}

_, err = io.Copy(file, r.Body)

return errors.Join(err, file.Close())
```

Check what closing a file returns: some storage reports a failed write only then. WriteReader does all of the above, and makes the directories above the file too.

No call takes a context. A request that's cancelled ends a copy through its own body or connection, and a call on a disk ends by itself, when its driver loses what it talks to or when the app stops.

#### Writing a file others read

Someone who opens a file while it's being written gets part of it. Write it under another name, and rename it once it's whole:

```go
next := "feed.json." + rand.Text() // crypto/rand's

err := uploads.WriteFile(next, feed, 0o644)
if err == nil {
	err = uploads.Rename(next, "feed.json")
}

if err != nil {
	return errors.Join(err, uploads.RemoveAll(next)) // does nothing when the write made no file
}

return nil
```

Every read then gets all of the old contents or all of the new, on every driver that can replace a file. One that can't fails as unsupported and changes nothing.

- **The file takes the new one's mode**, not the mode of the one it replaces, so give it the one its readers need. TempFile isn't for this: its files are for their owner alone.
- **Writers that may run at once each need a name of their own**, in every replica, or one renames what another is still writing. The random text gives them one.
- **Keep both names in one directory.** A directory that's a mount point of its own is another filesystem, which renaming can't cross.

#### The local driver

The files are in the directory root names, which nothing leads out of: a symbolic link to somewhere outside is refused, when it's read through and when it's written through. Make a link that stays inside relative. An absolute one is refused even then, since it's the system's root it starts from.

Point root at a directory below the top of a volume, not at the top itself. The top of an ext4 volume holds lost+found, which only root may read, so with its root there a disk fails a pattern that starts with a wildcard and looks inside what it matches, such as `*/*.csv`, with an error that names lost+found. With its root in a directory below, it doesn't.

A new file gets the permissions it's given, less what the process's umask takes away. Creating a file or a directory takes only the permission bits of a mode, on every driver, so a mode read from another file can be passed on as it is. Chmod passes on the rest too.

#### The memory driver

It's for development and tests: nothing outlives the app, two replicas share nothing, and whatever is written stays in the process's memory, without a limit. It refuses what a directory on a disk would, so code that works on it works there. It keeps a file's permissions and checks them, and not those of the directories above it.

#### Writing a driver

An app registers a driver of its own under a name, and a disk's entry picks it as it does any other. Any afero.Fs will do for its filesystem, so one that exists needs two short methods around it:

```go
func ProvideBucket() fx.Option {
	return filesystem.ProvideDriver("bucket", func(client *storage.Client) func(string, BucketConfig) (filesystem.Driver, error) {
		return func(_ string, cfg BucketConfig) (filesystem.Driver, error) {
			if err := configvalidator.Validate(&cfg); err != nil {
				return nil, err // reported under filesystem.<disk>.bucket
			}

			return &bucket{client: client, name: cfg.Name}, nil
		}
	})
}

type bucket struct {
	client *storage.Client
	name   string
}

func (b *bucket) Open(ctx context.Context) (afero.Fs, error) {
	if err := b.client.Check(ctx, b.name); err != nil {
		return nil, err
	}

	return bucketfs.New(b.client, b.name), nil
}

func (b *bucket) Close(context.Context) error {
	return nil
}
```

Return the section's problems as configvalidator gives them, without wrapping them, and each is reported under the key the operator wrote.

Code written against one disk runs on another only when both keep the whole contract, and not every afero backend does:

- **Building one opens nothing.** Open proves that the files can be reached, within its context, which ends as soon as the disks are open. A driver that needs a context for longer makes one in Open, and ends it in Close. An Open that fails releases all it acquired, since Close isn't called after it. Open may be called again after Close.
- **Close releases everything**, even when its context has ended, and ends every call still waiting. What becomes of a file still open is the driver's to say.
- **Names arrive settled**: relative to the root, without a leading slash and cleaned, `.` being the root, which never comes to be removed or renamed. Any other byte comes as it is, and a name may not be UTF-8. The mode of a new file or directory arrives with its permission bits alone, and the one Chmod is given whole; a driver that can't keep them says so. Opening a file that's there leaves its mode, and MkdirAll that of a directory.
- **No name leads outside the root**, through a symbolic link included, wherever the driver can prevent it. afero's own BasePathFs doesn't: it compares names, and follows a link out.
- **Nothing is made without being asked for.** Creating or renaming something fails when its parent isn't there, and when that's a file. MkdirAll makes what's missing, without failing because another caller made it first, and its error for a file where a directory should be doesn't match fs.ErrExist, which tells whoever makes a file's parents that the file is there already.
- **One caller creates a name exclusively**, with O_EXCL or Mkdir, however many try at once. The others fail with an error matching fs.ErrExist.
- **Renaming a file over another replaces it** with no moment at which neither is there, or fails as unsupported and changes nothing. Whoever has the replaced file open goes on reading it.
- **Renaming never loses what it isn't asked to replace.** A file over a directory, or a directory over a file, over one that holds something or into itself, fails and changes nothing. Unless it's into itself, the error doesn't match fs.ErrNotExist, since both names are there. A directory over an empty one may replace it or fail, as the driver has it. What's renamed to its own name stays as it was, whether that fails or not. What's renamed to another keeps its mode, and so does all that's in it, where the driver keeps modes.
- **Remove refuses a directory that holds something**, and leaves it as it was.
- **Nothing is under a file.** Opening, describing, changing or renaming a name there, and Remove, fail with an error matching fs.ErrNotExist, as for any other name where nothing is, though many systems have an error of their own for it. Creating something there fails too, and so does renaming something to there, with any error but one matching fs.ErrExist.
- **RemoveAll returns no error when nothing is at the name.** It may fail for a name under a file, as the os package's does: an FS looks at the parents then, and returns none.
- **A file is what io says it is**, at offsets too, where calls may come at once, so any function of io works on it. One opened only to read refuses a write, and one opened only to write a read. Reading a directory as a file fails, and so do opening one to write and listing a file. A file's Name is the name it was opened by.
- **The os package's flags mean what they do there**, and so do a file's position and its length. O_TRUNC empties a file that's there and is opened to write, with O_CREATE or without and though nothing is written, and O_CREATE alone doesn't. A write to one opened with O_APPEND, to read too or not, goes to the end of what the file holds by then.
- **What's told is the same from Stat and from a listing**, of anything but a symbolic link, which a listing describes as itself, and stays as it was when the file changes.
- **A listing read in parts gives each entry once**, never more than it's asked for and never none without an error, and then io.EOF by itself, never beside the last of them: a caller that stops at io.EOF would miss those. One asked for no number of entries, 0 or less, gives all that are left, and no error.
- **Errors match** fs.ErrNotExist, fs.ErrExist and fs.ErrPermission where they apply and nowhere else, and errors.ErrUnsupported for what the storage can't do. Nothing returns no error for what it didn't do.
- **Storage with symbolic links** implements afero.Lstater, so that walking a tree doesn't follow them, lists one that leads nowhere too, and removes a link rather than what it leads to.
- **Calls come from many goroutines at once.**

#### An fs.FS

Something that takes an fs.FS, such as html/template or http.FS, gets a disk through afero's own adapter:

```go
pages, err := template.ParseFS(afero.NewIOFS(templates), "pages/*.html")
```

## Test Helpers

[testing/filesystemtest](../testing/filesystemtest/README.md) gives a test a disk of its own, open and empty, for the code that keeps files:

```go
disk := filesystemtest.New(t)
```

It also proves that a driver keeps the contract above, for a driver's own tests. Give it a function that returns a new driver, not opened, over an empty root that no other uses:

```go
filesystemtest.Conformance(t, func(t *testing.T) filesystem.Driver {
	return &bucket{client: client, name: newBucket(t, client)}
})
```
