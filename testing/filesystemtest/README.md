# testing/filesystemtest

Test helpers for [filesystem](../../filesystem/README.md): a disk that's ready to use, for an app's tests, and a conformance suite that proves a driver keeps filesystem's contract, for the authors of drivers.

## Configuration

None. The disk is kept in memory, and the suite takes a function that returns the driver.

## Exported Members

| Name | Description |
|------|-------------|
| New | Returns a disk for the code a test tests: open, empty, kept in memory, the test's own, and closed when the test ends. It refuses what a directory on a disk would, as filesystem.Memory does, and has none of the suite's limits. |
| Conformance | Runs filesystem's driver contract as subtests, one per case, so a failure names the case. Each subtest calls the given function for a new driver, not opened, over an empty root that no other uses, and closes it when it ends, whether it passed or failed. Each call to the driver has 5s to return, and one that doesn't fails its case. |

## Usage

### Standalone

Code that takes a disk gets one of the test's own:

```go
func TestReceiptIsStored(t *testing.T) {
	t.Parallel()

	disk := filesystemtest.New(t)

	require.NoError(t, receipts.New(disk).Store("42", "paid"))

	got, err := disk.ReadFile("receipts/42.txt")
	require.NoError(t, err)
	assert.Equal(t, "paid", string(got))
}
```

#### Proving a driver

A driver's own tests run the suite against it. Return a new driver for each call, not opened, over an empty root that no other uses:

```go
func TestConformance(t *testing.T) {
	t.Parallel()

	client := startStorage(t) // an in-process server the driver talks to

	filesystemtest.Conformance(t, func(t *testing.T) filesystem.Driver {
		return bucketfilesystem.New(client, newBucket(t, client))
	})
}
```

The suite runs the driver through a disk, as an app uses it, and checks that:

- a driver works though the context it was opened with has ended, and can be opened again after it closed, on a context that has ended too;
- a name means the same however it's written, and comes back from a listing and from Stat as it was given. One that would match others if it were a pattern is listed, renamed and removed alone;
- a file reads, writes and seeks as io says, at offsets too, and every function of io that takes a reader or a writer, and each that one of them makes, does with a file what it does with the same bytes in memory. Calls at offsets may come at once;
- a file opens as its flags say, on a name that's free and on a file that's there: O_RDONLY, O_WRONLY and O_RDWR, each alone, with O_CREATE, and with O_CREATE and O_EXCL, and the two that write with O_TRUNC and O_APPEND too. One opened only to read refuses a write, as one opened only to write does a read;
- a file copies to and from another disk, and an appended write goes to its end, whoever wrote there last;
- a file's name is the one it was opened by;
- what isn't there, a name under a file included, is reported as missing, and nothing is created without its parent;
- a new file's mode is its permissions, and stays when it's opened again. A mode, special bits included, a time and an owner that are changed are what they're changed to, a directory's too;
- a write that failed, and a reader that did, is never a success;
- of several callers that create one name exclusively, one succeeds;
- a directory isn't read or written as a file, nor removed while it holds something, and a file isn't listed;
- removing a tree removes all of it and nothing else, and doing that again, or making a directory again, succeeds;
- renaming moves a file, or a directory with all in it, replaces a file with no moment at which neither is there, and leaves a file that's open readable. What's renamed keeps its mode, what's in a directory too, and stays when it's renamed to its own name;
- renaming a file over a directory, or a directory over a file, over one that holds something or into itself, fails and changes nothing, with an error that doesn't match fs.ErrNotExist unless it's into itself. A directory over an empty one may replace it or fail;
- a listing is whole and in order, of a directory that holds more than storage lists at a time too, one read in parts gives no more at a time than it's asked for, and ends, and patterns and walks find what's there;
- what was told of a file doesn't change with it, and is the same from Stat and from a listing;
- a symbolic link is walked and removed as itself, one that leads nowhere too;
- many calls at once don't get in each other's way, nor do callers that make the same directory.

Each call to the driver, to its filesystem or to a file it opened has 5 seconds to return. One that doesn't fails its case and is left behind, and the other cases still run. The limit isn't for what a case does with many calls, such as reading a file to its end: that has a minute, so a driver whose every call takes some milliseconds passes. Listing, renaming and removing a directory takes longer the more there is in it, so a single call that does any of those to the suite's largest has that minute too. A file, a copy, a listing or a walk that goes on past what the suite wrote, or keeps giving nothing, fails its case without waiting for either. Closing the disk has 5 seconds of its own, and fails only for itself. Subtests run one after another, and finish before Conformance returns. Run them under the race detector.

#### A driver that can do less

Not every storage can write at an offset, or past the end of a file, cut a file short, extend one, append, sync, change modes, or their special bits, times and owners, or replace a file by renaming. Any of those may fail with an error matching errors.ErrUnsupported, each apart from the others, and the suite then passes and says in its output, which `go test -v` shows, which isn't supported. Any other error fails the case, and so does an operation that's reported as done and wasn't.

Whoever opens a file by name has to find what was written to it, and its new length, once the one it was written through is closed. What's found before that isn't checked, and nor is whether an open file follows what others do to it.

Symbolic links are checked when the driver's filesystem is an afero.Linker, which makes them. On any other, and on one that answers that it can't, with an error matching afero.ErrNoSymlink or errors.ErrUnsupported, the case is skipped, and says that links weren't checked. Owners are checked where the test's user may change them, the system has the IDs the suite gives, and the driver tells them. Where they aren't, the output says so.

#### What a driver's own tests still have to show

The suite has no hold on what a driver talks to, so it can't bring these about:

- **Closing ends a call that's waiting**, such as one to a server that stopped answering.
- **An Open that failed left nothing behind**: no connection, and no attempt still under way.
- **No name leads outside the root through a symbolic link**, where the storage has links.
- **A failure of the storage is an error, and the right one**: a lost connection in the middle of a file isn't its end, and what the user may not read matches fs.ErrPermission.
- **What the driver says it can't keep**, such as a new file's permissions.
- **What two writes at the very same moment leave** in a file they both append to. The suite has them one after the other, through two open files, since not every storage that appends can do more.

### With fx

A test of a whole app lists filesystem's Module under fxtest with ProvideMemory, as the app does with its own drivers. A disk from New goes to code that's tested without the app.
