# Tasks

Three tiers, one pull request each (design.md, Migration Plan), starting once add-dialer's last tier has merged. "Verify" on a module
means `make fix`, `make lint`, `make test` (race, with Docker running) and `make vulncheck` on it, all passing. Tests are written first,
and each runs and fails before the code it covers. "The scenarios of X" means the requirement of that name, each scenario as a test.

## 1. Tier 1: filesystem, disks and drivers

- [x] 1.1 Create `filesystem` at 0.1.0: go.mod, Makefile, VERSION, a README from `go run ./cmd/pkg readme new`, `filesystem.go` with the
  package doc, `errors.go`, and `make gowork`. Done when `make -C filesystem lint` runs
- [x] 1.2 Confirm design.md's Context against the versions go.mod then pins, and record any difference in design.md under "Decided during
  implementation". Done when each claim about afero and `os.Root` has been checked in the source or by a test
- [x] 1.3 `driver.go` and `config.go`: `Driver` with its contract in the godoc, `ProvideDriver`, `Config`, `DiskConfig` and
  `ProvideConfig`, as design.md Decisions 1 and 2 describe, and a mockgen directive beside `Driver` with `make -C filesystem generate`
  run. Test, through the wiring alone, each shape a constructor of either kind can wrongly have, that `local` can't be registered by
  another, and a config loaded from a file by configloader. Done when they pass
- [x] 1.4 `disks.go` and `module.go`: `Disks`, `New`, `Params`, `ProvideDisk` and `Module`, as Decision 3 describes, with an `FS` that
  only holds what its driver opened. Test with mock drivers the scenarios that end in an error or count calls of "Disks are declared in
  code", "Drivers are listed by the developer", "Each disk's driver resolves among those listed", "The app's sections match the registered
  drivers", "A disk is asked for by its name" and "A disk in use opens as the app starts", a section's problem under its full key, an
  unused disk that's never built, one of two that fails while the other is still opening, that a driver whose `Open` failed isn't closed,
  asking for one name from many goroutines, and a `ProvideConfig` whose constructor can't be called. Done when they pass under `-race`

## 2. Tier 1: filesystem, what a disk promises

- [x] 2.1 `fs.go`: `FS` with afero's thirteen methods and `LstatIfPossible`, its names and its modes, as Decisions 1 and 4 describe. Test
  the scenarios of "Names are relative to the disk's root", "No name leaves the disk" and "The root stays" against a mock driver that must
  not be called for a refused name, that only permission bits reach it, that a file comes back as the driver's own, every method before
  the app has started and after it has stopped, and a fuzz test that whatever reaches the driver has the form `fs.ValidPath` asks for,
  UTF-8 aside. Done when they pass
- [x] 2.2 `helpers.go`: the methods for afero's functions, as Decision 1 divides them. Test the scenarios of "A failed write is never a
  success", "What's missing is reported as missing", "A pattern finds names or fails" and "Temporary files stay on the disk", each way
  `WriteReader` and `SafeWriteReader` can fail, a directory in the middle of a pattern that can't be read, a missing file and a taken name
  each reported through a wrapped error, a name under a file on a driver that gives a plain error for it, on one that fails for the
  parents too, and one whose parents are all directories, and every method before the app has started. Done when they pass
- [x] 2.3 `local.go`: `Local`, `NewLocal`, `LocalConfig` and `ProvideLocal`, as Decision 5 describes. Test the scenarios of "The local
  driver stays in its root", "A local root has to be there" and "Only permissions count in a new file's mode", an absolute link to
  somewhere inside, a root that's a file, a relative root, and that a file still has `io.WriterTo`, `io.ReaderFrom` and `syscall.Conn`.
  Done when they pass
- [x] 2.4 `memory.go`: `Memory`, `NewMemory` and `ProvideMemory`, as Decision 6 describes. Test each row of its table, a file's
  information from a listing included, the scenarios of "The memory driver keeps files in the process", "What's known of a file is as it
  was" and "Appending never overwrites", and many goroutines writing, renaming and removing at once. Done when they pass under `-race`
- [x] 2.5 Test under fxtest, over our two drivers and one of the test's own, the scenarios task 1.4 left because they read or write files:
  those of "An app can bring a driver of its own", "Only the section in use is checked", "A disk works only while the app runs", "Disks
  close after their users" and "Disks can be built by hand", and the rest of those 1.4 names. Done when they pass under `-race`
- [x] 2.6 Write task 4.2's suite now, in workspace mode and outside this tier's pull request, since its module needs this one published,
  and run it over both drivers, twice over a start and a stop. It covers the scenarios of every requirement of the filesystem spec from
  "Files work with io" to "Walking doesn't follow symbolic links", and "A disk is safe for concurrent use". Fix what it finds and add what
  the memory driver lacked to Decision 6's table. Done when every case passes on both
- [x] 2.7 `filesystem/README.md`: the config as a table and a file, declaring and asking for a disk, `io.Copy`, writing under another name
  and renaming, reading in a start hook rather than a constructor, a driver over an afero backend with its contract, `afero.NewIOFS` for
  an `fs.FS`, relative links, what memory is for, and use without fx. Done when `make lint` passes and every export has a row

## 3. Tier 1: the whole of it

- [x] 3.1 The root README's Modules row, in order, and filesystem's placement for `pkg docs`, beside the other modules with drivers or
  backends. Done when the row is there and a placement test passes
- [x] 3.2 Verify `filesystem`
- [x] 3.3 `make gowork`, and bump `cmd/pkg/VERSION` by a patch above what main holds (baked values and a placement note). Done when `make
  check-generated` and `make check-readmes` pass and `cmd/pkg` verifies
- [x] 3.4 Run `make sweep`. If it fails, fix, and repeat 3.2, 3.3 and the sweep until it passes
- [x] 3.5 Review round 1: the README's recipe for a file others read keeps the mode meant for it and removes what it wrote when it fails,
  with a test on the local driver, and the modes `TempFile` and `TempDir` create with are documented
- [x] 3.6 Review round 1: `Glob` leaves out what's past a symbolic link the disk can't follow, and still fails for a directory that can't be
  read and a lost server. Test a link that leads out, one that loops and an absolute one on the local driver, and with a mock one that
  only failed once. Taken back by 3.9
- [x] 3.7 Review round 1: `IsEmpty` goes by an entry before `io.EOF` and returns no answer beside an error. The contract and the suite of 2.6
  have `io.EOF` come by itself
- [x] 3.8 Repeat 3.2, 3.3 and the sweep. Done when they pass
- [x] 3.9 Review round 2: take 3.6 back, so `Glob` leaves out only what isn't there. Test that a link that leads out, one that loops and an
  absolute one each fail a pattern with an error that names it, and so do a link to a stale mount and a directory only root may read. The
  godoc and the README say what one of them does to a pattern, and that a disk's root goes below the top of a volume
- [x] 3.10 Review round 2: `Params.Drivers` says that each disk needs a driver of its own, in its comment and its README row
- [x] 3.11 Repeat 3.2, 3.3 and the sweep. Done when they pass
- [x] 3.12 Review round 3: on the local driver `MkdirAll` over a file, and `WriteReader` and `SafeWriteReader` under one, fail with an error
  that doesn't match `fs.ErrExist`. Test it on both drivers, and add it to the contract and the suite of 2.6
- [x] 3.13 Review round 3: on the local driver each lookup of a name under a file matches `fs.ErrNotExist`, and renaming a directory over a
  file doesn't. Test it on both drivers, and add it to the contract and the suite of 2.6
- [x] 3.14 Review round 3: the godoc and the README say when a link or a directory fails a pattern, and that only creating something cuts a
  mode to its permissions
- [x] 3.15 Repeat 3.2, 3.3 and the sweep. Done when they pass
- [x] 3.16 Review round 4: `Driver`'s godoc and the README's contract have the same promises, `RemoveAll` of what isn't there among them, and
  `Walk`'s godoc and row say that it visits a directory it can't read twice. Done when 3.2, 3.3 and the sweep pass again

## 4. Tier 2: testing/filesystemtest (waits for filesystem 0.1.0 to be published)

- [x] 4.1 Create the module at 0.1.0, as 1.1 does. Done when `make -C testing/filesystemtest lint` runs
- [x] 4.2 `conformance.go`: `Conformance`, as design.md Decision 8 describes, from the suite task 2.6 wrote. Test the scenarios of the
  filesystemtest spec but the last, leaving the sftp driver to 5.6. Add a case for every function and wrapper of `io`, and the scenario
  "Every function of io". Run it over the local and memory drivers, and over one broken driver for each case, among them: a removal that
  does nothing, a write at an offset that does nothing, a listing that never ends, one whose last entries come with `io.EOF`, a missing
  parent created, an appended part that overwrites, a file named by its full path, a context kept from opening, a file's information that
  follows it, from a listing alone too, an open file that's lost when its name is replaced, and a call that never returns. Done when the
  first two pass, memory's output saying that links weren't checked, and each of the others fails on the case it breaks, within the stated
  limit
- [x] 4.3 Run it over a driver that answers `errors.ErrUnsupported` to everything the spec lets it, and over one that answers it to
  something else. Done when the first passes with each named in the output, and the second fails
- [x] 4.4 `disk.go`: `New`. Test the scenario of "A test can have a disk in one line", from parallel tests. Done when it passes
- [x] 4.5 `testing/filesystemtest/README.md`, which says what a driver's own tests still have to show, and a `## Test Helpers` section in
  `filesystem/README.md` with a bump of `filesystem/VERSION` to 0.1.1 (patch: docs). In the same file, "Copying" says that any function of
  `io` works, with `io.Copy` as the example, and both contracts, this README's and `Driver`'s godoc, gain what the suite checks and they
  leave out: renaming over a file leaves no gap or fails as unsupported, `Remove` refuses a directory that holds something, and one caller
  wins an exclusive create. Done when `make check-readmes` passes
- [x] 4.6 Verify `testing/filesystemtest` and `filesystem`
- [x] 4.7 The root README's row, `make gowork`, and a patch bump of `cmd/pkg/VERSION` (baked values). Done when `make check-generated`
  passes and `cmd/pkg` verifies
- [x] 4.8 Run `make sweep`. If it fails, fix, and repeat 4.6, 4.7 and the sweep until it passes
- [x] 4.9 First review: fail a driver that empties a file it opens with `O_CREATE` alone, gives a listing whole for a part, removes before
  it renames, drops a write to a file opened to read or an offset write to one opened for appending, or drops a mode's special bits. Each
  is one of the broken drivers, and is caught by its case
- [x] 4.10 First review: pass a driver that takes a millisecond for each call, one that's a `Linker` and can't link, one whose open files
  are as they were when opened, and one that cuts a file and can't extend it. The limit is each driver call's. Each is run by a test
- [x] 4.11 First review: both contracts, the suite's README and `Conformance`'s godoc name the renames that are refused, and no goroutine
  is left when a write fails. Done when `make check-readmes` and a test of the second pass
- [x] 4.12 Repeat 4.6, 4.7 and the sweep after the first review
- [x] 4.13 Second review: fail a driver that loses a file renamed to its own name, whose `ReadDir` gives everything for a part, that ignores
  `O_APPEND` beside `O_RDWR`, that empties a file for `O_TRUNC` only beside `O_CREATE`, or that says something is there for a rename to under
  a file. Each is one of the broken drivers. Pass one whose files may be closed once alone
- [x] 4.14 Second review: `New`'s disk has none of the suite's limits, a file that never ends through `ReadAt` or `WriteTo` fails its case
  at once, and closing the disk has 5s of its own. Test each
- [x] 4.15 Second review: go through `OpenFile`'s flags, the methods of `afero.Fs` and `afero.File` and each line of `Driver`'s contract, and
  add a check, with a broken driver, for what could still be wrong and pass. Both contracts, the README and the godoc say what's checked
- [x] 4.16 Repeat 4.6, 4.7 and the sweep after the second review
- [x] 4.17 Third review: fail a driver whose listing holds `.`, that removes what a name matches as a pattern, that loses what's past a
  thousand when it renames a directory, that looks before it creates, that empties a file only once something is written, that gives what's in
  a renamed directory new modes, or whose listing makes up a mode or a time. Each is one of the broken drivers
- [x] 4.18 Third review: pass a driver that takes 5ms for each file it removes, one whose root has the setgid bit, and one on a system without
  the IDs the suite uses, the last two checked on Linux too. Each is one of the good drivers
- [x] 4.19 Third review: take out the case over `testing/fstest`, with what's said of it, and have both contracts say what the spec does
- [x] 4.20 Repeat 4.6, 4.7 and the sweep after the third review
- [x] 4.21 Fourth review: pass a driver that reads one call at a time at 10ms each, with room to spare, and one that stores what's appended
  once the file is closed. Both are among the good drivers, the first skipped under `-short`
- [x] 4.22 Fourth review: close a driver or a file that opens once the suite has given up. Test both
- [x] 4.23 Fourth review: both contracts say that a part of a listing is never empty without an error, and that `O_TRUNC` empties a file
  that's opened to write. The suite's README and godoc say which flags it tries
- [x] 4.24 Repeat 4.6, 4.7 and the sweep after the fourth review

## 5. Tier 3: ssh/sshfilesystem (waits for filesystem 0.1.1 and filesystemtest 0.1.0 to be published)

- [x] 5.1 Create the module at 0.1.0, as 1.1 does, and write the in-process server in `helpers_test.go`: x/crypto with `pkg/sftp`'s own
  server behind it, and switches to drop the session or the connection, to stop answering at the SFTP start or at a chosen request, to
  change its version message in passing so that OpenSSH's rename or sync extension is missing, since `pkg/sftp` sets those for the whole
  process, to refuse mode changes, to delay each answer and to count connections. Done when a plain `pkg/sftp` client reads a file through
  it
- [x] 5.2 `config.go` and `settings.go`: `Config` and its `Validate`, `Settings`, `WithSettings` and `AsSettings`. Test the scenario of
  "The operator names the server and the root", and a bad setting. Done when they pass
- [x] 5.3 `connection.go`: the shared connection of design.md Decision 7. Test the scenarios of "Opening proves the server and the root",
  "A lost connection is made again when it's needed" and "A dead server doesn't hold calls for ever", a session that ends while its SSH
  connection stays up, closing during an attempt, an `Open` whose context ends during one and a connection that then comes late, opening
  again after closing, and that no goroutine is left. Done when they pass under `-race`, ten times over
- [x] 5.4 `fs.go` and `file.go`: the filesystem and its files, with the answers translated as Decision 7 lists. Test the scenarios of "A
  disk keeps filesystem's contract on a server", "A loss is told apart", "One bad call doesn't end the others" and "The server decides a
  new file's mode", a loss during each way of reading and writing a file, one that a send meets first with the socket's own error, one
  right after a real end of file, a reader and a writer that fail with errors of their own, one of them wrapping `io.EOF`, each error
  `pkg/sftp` makes itself leaving the connection up, a file copied after it was removed, an upload from a reader of small parts counted in
  writes, the scenarios of "Reading ahead is never seen", reads at offsets from many goroutines at once and at scattered ones counted in
  bytes asked for, `iotest.TestReader`, that nothing is held once a file is closed, a name under a file on a server that only says it
  failed, and an error that never holds the root's path. Done when they pass
- [x] 5.5 Test the scenarios of "Reading in order isn't held to one request at a time" with a delay of 10ms each way. Done when it passes
  three times in three under `-race`
- [x] 5.6 `driver.go` and `module.go`: `Driver`, `New`, `Params` and `Module`, tested under fxtest with the real modules, and
  `filesystemtest.Conformance` over the in-process server. Done when both pass
- [x] 5.7 Integration tests against OpenSSH in a container, skipped under `-short`: the suite, a root given relative to the user's
  directory, a user confined with a chroot, a server restarted between two calls and during a download, a file whose name isn't UTF-8
  listed and then opened, and a file the user may not read. Done when they pass
- [x] 5.8 `ssh/sshfilesystem/README.md`: the section, wiring beside `sshclient.Module` and `filesystem.Module`, who decides a file's mode,
  that links are the server's to confine and how, what a lost server looks like and for how long, how long a call waits while the server
  can't be reached, sharing one connection, appending from two clients, how far a file reads ahead and what it holds, that what another
  client writes can be missed by as much, and why an upload is slower than a download. Done when `make lint` passes and every export has a
  row
- [x] 5.9 Verify `ssh/sshfilesystem`
- [x] 5.10 First review: take `WriteTo` out, so a file can be used, closed and copied within itself while it's copied. A server that answers
  16 KiB at most is asked for no more than three times the file. A seek forward within what's held keeps the rest, tested with a tar file
  over the slow link and with a write after the seek, and nothing is held once `io.EOF` is returned. Each has a test that failed before
- [x] 5.11 First review: `RemoveAll` asks for the name to be removed first, and never goes into what a link leads to, on a server that
  describes a link as its target too. A link that the server won't remove is never reported as gone. Done when both are tested with the
  removal granted and refused, and the target keeps its files
- [x] 5.12 First review: a part of a listing is the caller's to append to, a zero time leaves that one as it is and one the protocol can't
  carry is unsupported, and a server's text with a backslash isn't passed on. Each has a test that failed before
- [x] 5.13 Repeat 5.9 after the first review
- [x] 5.14 Second review: what ProFTPD says is a directory is read as a link before it's taken for one, so walking never follows a link there,
  for one more request a directory and none for anything else. The suite runs over a server that describes links so
- [x] 5.15 Second review: reading in order and at offsets make room for each other within 1 MiB, and neither is held to less than 32 KiB a
  round trip when both go on at once. Each is tested over the slow link
- [x] 5.16 Second review: a refused rename is unsupported only when the server says no more than that it failed, reading and writing no bytes
  fail on a file that's closed or lost, and no error of the package is a variable outside `errors.go`. The first two have tests that failed
  before
- [x] 5.17 Repeat 5.9 after the second review
- [x] 5.18 Third review: `RemoveAll` takes a directory that went while it looked for removed, and still fails for a link that the server
  won't remove. Tested with the directory gone at each request
- [x] 5.19 Third review: a create or a `Mkdir` that's refused with nothing there is asked for again, five times at most and never after a
  loss, so its error says that something is there when that's why. Tested with the removal between the two requests, and with a server
  that always refuses
- [x] 5.20 Third review: nothing is held once a file has been read to its length, when the server has said that it ends there, and status
  11 is taken as a bare refusal is. Each has a test that failed before
- [x] 5.21 Repeat 5.9 after the third review
- [x] 5.22 Fourth review: nothing refers to a buffer that isn't counted, tested by what's left in memory after a collection
- [x] 5.23 Fourth review: opening a named pipe to read fails as unsupported, and no open is sent. Tested by the requests, and on OpenSSH
  with a download beside it
- [x] 5.24 Fourth review: the test of both ways of reading at once goes by the requests on the way at once. Done when it fails with both
  held to 32 KiB
- [x] 5.25 Repeat 5.9 after the fourth review
- [x] 5.26 Fifth review: a read that's answered with neither data nor an error fails, and says so, after what came before it. Tested for
  each way of reading, in small parts and in one, with the answer at the start and further on, and run over rclone by hand
- [x] 5.27 Fifth review: `Driver`'s godoc says which calls may be sent again
- [x] 5.28 Repeat 5.9 after the fifth review
- [x] 5.29 Sixth review: `MkdirAll` never says that something is there, a link that leads nowhere included, and a directory that another
  caller made first is no failure. Tested over the in-process server and OpenSSH
- [x] 5.30 Sixth review: every use of a lost file says so, `Sync` and what's refused before it's sent included. Tested for each method, on
  a server with the sync extension and on one without
- [x] 5.31 Sixth review: opening with `os.O_SYNC` is unsupported and sends nothing, and the README says to call `Sync` instead. It and the
  godoc say that a time left alone loses its fraction
- [x] 5.32 Repeat 5.9 after the sixth review
- [x] 5.33 Seventh review: what's read ahead goes up only while answers come within a quarter of the keepalive interval, and comes down
  when they don't. Tested over a link that's slowed down, with one file and with four, and by what's asked for. The tests over 20ms stay
  as they are
- [x] 5.34 Seventh review: a root that's a link is the directory it leads to, tested by walking it and with the suite over one
- [x] 5.35 Seventh review: any name costs a bounded number of requests, and one of more than 4,096 bytes none. Tested with a file in the
  way at several depths
- [x] 5.36 Seventh review: nothing makes the root or puts a file in its place. Tested with the root there and gone
- [x] 5.37 Repeat 5.9 after the seventh review
- [x] 5.38 `RemoveAll` removes all it can at every depth and returns the first error, and a loss ends it. Tested with the same tree over
  the server and over the local driver, and with a loss halfway
- [x] 5.39 An answer that says OK and lacks what was asked for fails the call, for every kind of answer that can be checked. Tested for
  each call that needs one, the root check included
- [x] 5.40 Repeat 5.9

## 6. Tier 3: the whole of it

- [x] 6.1 Run an fx app from the workspace with two disks, by hand: `driver: local`, then `driver: memory`, then `driver: sftp` against
  OpenSSH in a container, changing only the config, each uploading through an HTTP handler, listing and downloading 100 MiB. Write the
  results into design.md. Done when the same code works on all three, and a file of that size comes back with the same checksum
- [x] 6.2 `docs/filesystem.md` from Decisions 1, 3, 4, 5, 6, 7 and 8, a pointer in `docs/ssh.md` where it says sshclient has no SFTP, and
  the root README's row and docs line. Correct `docs/layout.md`, "Stores and backends", where it says that in a client's group the group's
  name is the operator's word: `driver: sftp` picks sshfilesystem. Such a package starts with its client's name, which is usually the
  operator's word too. Done when each link resolves and that section holds for sshfilesystem
- [x] 6.3 Point `ssh/sshclient/README.md` to the driver where it says how to copy files, with a patch bump of its VERSION above what main
  holds, and give the driver the placement filesystem has for `pkg docs`. Done when `make check-readmes` and the placement test pass, and
  sshclient verifies
- [x] 6.4 `make gowork`, and a patch bump of `cmd/pkg/VERSION` (baked values and a placement note). Done when `make check-generated` and
  `make check-readmes` pass and `cmd/pkg` verifies
- [x] 6.5 Run `make sweep`. If it fails, fix, and repeat 5.9, 6.3, 6.4 and the sweep until it passes
- [x] 6.6 First review: `filesystem/README.md` names this driver among the driver modules, with a patch bump of its VERSION above what main
  holds. Done when `filesystem` verifies
- [x] 6.7 First review: the driver's README, `docs/filesystem.md` and design.md say that `io.Copy` reads ahead, and the README what ProFTPD
  gets wrong. Done when `make check-readmes` passes and each link resolves
- [x] 6.8 Repeat 6.4 and the sweep after the first review
- [x] 6.9 Second review: the driver's README says how to see what another server keeps, and what to use on ProFTPD in place of `Mkdir`. It,
  `docs/filesystem.md` and design.md say how links and the room for reading ahead are settled. Done when `make check-readmes` passes and each
  link resolves
- [x] 6.10 Repeat 6.4 and the sweep after the second review
- [x] 6.11 Third review: `ssh/sshclient/README.md` names the client whose sessions run a command. Done when sshclient verifies
- [x] 6.12 Repeat 6.4 and the sweep after the third review
- [x] 6.13 Repeat 6.4 and the sweep after the fourth review
- [x] 6.14 Fifth review: the README says what `pkg/sftp` says of AWS Transfer, and `docs/filesystem.md` says no more of links and refusals
  than the code does
- [x] 6.15 Repeat 6.4 and the sweep after the fifth review
- [x] 6.16 Repeat 6.4 and the sweep after the sixth review
- [x] 6.17 Seventh review: the README says what a slow link needs, which calls wait for two attempts and which named pipes aren't caught,
  and `docs/filesystem.md` has no count of the suite's drivers
- [x] 6.18 Repeat 6.4 and the sweep after the seventh review
- [x] 6.19 design.md lists what was found and left, and `docs/filesystem.md` says what an empty answer does
- [x] 6.20 Repeat 6.4 and the sweep
