# filesystem Specification

## Purpose

Gives an app named disks to keep files on, each on a driver its operator chooses among those the code lists, with the same names,
results and failures whichever driver it is.

## Requirements

### Requirement: Disks are declared in code

The code SHALL declare each disk by name, and operator config SHALL configure only declared ones. A key under the filesystem section
that names no declared disk SHALL fail startup with `ErrUndeclared`, naming the declared ones. A name SHALL hold only lowercase
letters, digits, `-` and `_`, any other failing startup with `ErrInvalidName`, and one declared twice with `ErrDuplicateDisk`.

#### Scenario: A mistyped disk fails startup

- **GIVEN** an app that declares the disks uploads and reports
- **WHEN** the operator's config has an entry under `filesystem.upload`
- **THEN** startup fails with `ErrUndeclared`, naming `filesystem.upload`, reports and uploads

#### Scenario: A disk declared twice fails startup

- **WHEN** two modules of one app each declare the disk uploads
- **THEN** startup fails with `ErrDuplicateDisk`, naming uploads

### Requirement: Drivers are listed by the developer

filesystem SHALL register no driver of its own accord, its own two included: an app has those it lists. A name registered twice
SHALL fail startup with `ErrDuplicateDriver`.

#### Scenario: Memory is there only when listed

- **GIVEN** an app that lists only the local driver
- **WHEN** a disk's `driver` is `memory`
- **THEN** startup fails with `ErrUndeclared`, naming local as the only driver listed

#### Scenario: A driver registered twice fails startup

- **WHEN** two drivers are registered under the name sftp
- **THEN** startup fails with `ErrDuplicateDriver`, naming sftp

### Requirement: Each disk's driver resolves among those listed

Every declared disk SHALL resolve its `driver` at startup, whether or not anything uses it: unset, the only driver listed; with
several, it's required, and startup fails with `ErrChoiceRequired`; naming none of them, with `ErrUndeclared`; with none listed,
with `ErrNothingDeclared`. Each error SHALL name the key, `filesystem.<disk>.driver`, and the drivers.

#### Scenario: The only driver

- **GIVEN** an app that lists only the memory driver and declares the disk uploads
- **WHEN** the app starts with no filesystem section in its config
- **THEN** uploads keeps its files in memory

#### Scenario: Several drivers and no choice

- **GIVEN** an app that lists the local and memory drivers
- **WHEN** the entry for uploads sets no `driver`
- **THEN** startup fails with `ErrChoiceRequired`, naming `filesystem.uploads.driver`, local and memory

#### Scenario: A mistyped driver on a disk nobody uses

- **WHEN** a declared disk that nothing asks for sets `driver: lcoal`
- **THEN** startup fails with `ErrUndeclared`, naming its `driver` key and the drivers listed

### Requirement: An app can bring a driver of its own

An app SHALL be able to register a driver under a name of its choice, which a disk's `driver` then picks as it does ours. The
driver SHALL be built once for each disk in use, from the disk's name and the section its entry holds under the driver's name, and
MAY serve any filesystem that implements afero's interface.

#### Scenario: A driver filesystem doesn't know

- **GIVEN** an app that registers a driver named bucket over an afero backend, and whose config names a `bucket` section
- **WHEN** something uses the disk archive, whose `driver` is `bucket`
- **THEN** the driver is built with the name archive and that entry's `bucket` section, and files written to archive are in the
  backend

### Requirement: Only the section in use is checked

An entry MAY hold a section for each driver the app's config names, under the driver's name. Only the section of the driver it
resolves to SHALL be checked, once something asks for the disk, and a problem there SHALL fail whatever asked, naming its full
key. So environments can differ by `driver` alone.

#### Scenario: Environments differ by driver alone

- **GIVEN** two configs alike but for the `driver` of uploads, `local` in one and `memory` in the other, each with the same `local`
  section
- **WHEN** the app starts on each and writes a file to uploads
- **THEN** the first writes it under the local root and the second keeps it in memory

#### Scenario: An incomplete section in use

- **GIVEN** the disk uploads with `driver: local` and a `local` section with no root
- **WHEN** something asks for uploads
- **THEN** the app fails to build, naming `filesystem.uploads.local.root`

#### Scenario: An incomplete section nobody uses

- **GIVEN** the same disk, which nothing asks for
- **WHEN** the app starts
- **THEN** startup succeeds

### Requirement: The app's sections match the registered drivers

Each driver section the app's config names SHALL be keyed by a registered driver's name and typed as that driver's section. One
that names no registered driver SHALL fail startup with `ErrUndeclared`, and one of another type with `ErrInvalidBuild`. A
registered driver the config names no section for SHALL be built from a zero section.

#### Scenario: A section for no registered driver

- **GIVEN** an app whose config names an `sftp` section and which doesn't list the sftp driver
- **WHEN** the app starts
- **THEN** startup fails with `ErrUndeclared`, naming the field and the registered drivers

### Requirement: A disk is asked for by its name

Asking for a declared disk by name SHALL return the same disk every time. Asking for one no code declared SHALL fail with
`ErrUndeclared`, naming it and the declared ones, and a name that breaks the name rule with `ErrInvalidName`.

#### Scenario: Two services share a disk

- **GIVEN** two services that each ask for the disk uploads
- **WHEN** one writes a file and the other reads it
- **THEN** the second gets the file, and the disk was opened once

#### Scenario: A disk no code declares

- **GIVEN** an app that declares only the disk uploads
- **WHEN** a constructor asks for upload
- **THEN** the app fails to build with `ErrUndeclared`, naming upload and uploads

### Requirement: A disk in use opens as the app starts

Every disk asked for while the app is built SHALL open when the app starts, before the start hooks of what asked for it, and SHALL
be proved to work. One that doesn't open SHALL fail startup, naming it, and those that did SHALL be closed. A disk nobody asks for
SHALL never open.

#### Scenario: A disk read in a start hook

- **GIVEN** a service that asks for the disk reports in its constructor
- **WHEN** its own start hook reads a file from reports
- **THEN** it gets the file

#### Scenario: One of two disks can't open

- **GIVEN** the disks uploads and reports, both in use, and reports on a directory that isn't there
- **WHEN** the app starts
- **THEN** startup fails, naming reports, and uploads is closed

#### Scenario: Two slow disks

- **GIVEN** two disks in use that each take a second to open
- **WHEN** the app starts
- **THEN** both are open after about one second, not two

### Requirement: A disk works only while the app runs

A call to a disk before the app has started or after it has stopped SHALL fail with `ErrNotStarted`, never panic. Asking, while
the app runs, for a disk nothing had asked for SHALL fail with `ErrStarted`.

#### Scenario: A read in a constructor

- **WHEN** a constructor reads a file from a disk it has just asked for
- **THEN** the read fails with `ErrNotStarted`

#### Scenario: A disk asked for too late

- **GIVEN** an app that has started, in which nothing has asked for the declared disk reports
- **WHEN** something asks for reports
- **THEN** it fails with `ErrStarted`, naming reports

### Requirement: Disks close after their users

Every open disk SHALL close once when the app stops, after the stop hooks of what asked for it, and closing SHALL end any call to it
that's still waiting. A file still open then MAY stop working, which depends on the driver. An app that's started again SHALL get its
disks open again.

#### Scenario: A last write on stop

- **GIVEN** a service whose stop hook writes a file to a disk it asked for
- **WHEN** the app stops
- **THEN** the file is written, and the disk closes afterwards

#### Scenario: A second start

- **WHEN** an app with a local disk is stopped and started again
- **THEN** the disk reads what it held before

### Requirement: Names are relative to the disk's root

Every driver SHALL read a name the same way: slash-separated and relative to the disk's root, with a leading slash, a doubled one
or a `.` element making no difference. `.` and `/` SHALL name the root itself. An empty name, and one with a NUL byte, SHALL fail
with an error matching `fs.ErrInvalid`, before the driver is asked. Any other byte SHALL reach the driver as it is.

#### Scenario: A leading slash

- **GIVEN** a file written to a disk as `reports/may.csv`
- **WHEN** it's read as `/reports/may.csv`, and as `./reports//may.csv`
- **THEN** both reads return its contents, whichever driver the disk is on

#### Scenario: An empty name doesn't mean the root

- **WHEN** a caller whose directory name came out empty removes everything under it
- **THEN** the call fails with an error matching `fs.ErrInvalid`, and nothing is removed

#### Scenario: A name that isn't UTF-8

- **GIVEN** a file on the server whose name holds the Latin-1 byte for an accented letter
- **WHEN** its directory is listed and the file is opened by the name the listing gave
- **THEN** it opens

### Requirement: No name leaves the disk

A name that would lead above the disk's root SHALL fail with an error matching `fs.ErrInvalid`, and SHALL never be read as a name
inside it. A name that only starts with two dots is a name like any other.

#### Scenario: A name that climbs out

- **WHEN** `../../etc/passwd` is read from a disk
- **THEN** the read fails with an error matching `fs.ErrInvalid`, whichever driver the disk is on

#### Scenario: A name that climbs and comes back

- **WHEN** `a/../b.txt` is written to a disk and `b.txt` is read
- **THEN** the read returns what was written

#### Scenario: A name that starts with two dots

- **WHEN** `..data/key` is read from a disk that holds it, as a mounted Kubernetes secret does
- **THEN** the read returns its contents

### Requirement: The root stays

Removing the disk's root, renaming it, or renaming something to it SHALL fail with an error matching `fs.ErrInvalid`, and change
nothing.

#### Scenario: Removing everything under the root

- **WHEN** everything under `/` is removed from a disk that holds files
- **THEN** the call fails with an error matching `fs.ErrInvalid`, and the files are still there

### Requirement: Files work with io

An open file SHALL keep the contracts of `io.Reader`, `io.Writer`, `io.Seeker`, `io.ReaderAt`, `io.WriterAt` and `io.Closer`, so any
function of `io`, and the rest of the standard library, works on it as it is. A disk SHALL hand out the driver's own file, so the quicker
ways of copying a file has are used.

#### Scenario: Copying a file between disks

- **GIVEN** a file on a local disk and a memory disk
- **WHEN** the file is opened on one, created on the other and copied with `io.Copy`
- **THEN** the copy holds the same bytes, and `io.Copy` reports their number

#### Scenario: Every function of io

- **GIVEN** a file on a disk, and the same bytes in memory
- **WHEN** each function of `io` that takes a reader or a writer, and each reader and writer it makes around one, is used on both
- **THEN** both give the same bytes, counts and errors, whichever driver the disk is on

#### Scenario: Seeking before the start

- **WHEN** an open file is asked to seek to an offset before its start
- **THEN** the call fails, and the file's position is unchanged

### Requirement: A file's name can be given back to its disk

The name an open file reports SHALL be one the disk takes for the same file, and SHALL never be a path outside the disk.

#### Scenario: Removing a file by its own name

- **GIVEN** a file just created on a local disk as `a/b.txt`
- **WHEN** the disk is told to remove the name the file reports
- **THEN** the file is gone

### Requirement: What's missing is reported as missing

Opening, reading, listing, renaming or removing something that isn't there SHALL fail with an error matching `fs.ErrNotExist`, and
asking whether it exists SHALL answer no without an error. So SHALL asking about a name under a file, where nothing can be. An
existence check that couldn't be made SHALL return its error.

#### Scenario: A missing file

- **WHEN** a file that isn't there is read, and the disk is asked whether it exists
- **THEN** the read fails with an error matching `fs.ErrNotExist`, and the answer is no with no error

#### Scenario: A name under a file

- **GIVEN** the file `a.txt`
- **WHEN** the disk is asked whether `a.txt/b.txt` exists
- **THEN** the answer is no with no error, whichever driver the disk is on

### Requirement: Nothing is created without its parent

Creating a file or a single directory, or renaming something, SHALL fail with an error matching `fs.ErrNotExist` when the parent
directory isn't there, and SHALL fail when the parent is a file. Creating a directory with all its parents, and writing a file from a
reader, SHALL create what's missing.

#### Scenario: A missing parent on any driver

- **WHEN** `2027/01/a.txt` is written with its bytes given at once, to an empty disk
- **THEN** the write fails with an error matching `fs.ErrNotExist`, on the memory driver too

#### Scenario: Writing from a reader

- **WHEN** `2027/01/a.txt` is written from a reader, to an empty disk
- **THEN** the directories are created and the file holds what the reader gave

#### Scenario: A file where a directory should be

- **GIVEN** the file `a.txt`
- **WHEN** `a.txt/b.txt` is written, and the directory `a.txt` is created with all its parents
- **THEN** both calls fail and `a.txt` is unchanged

### Requirement: Only permissions count in a new file's mode

Creating a file or a directory SHALL take the permission bits of the mode it's given and ignore the rest, on every driver, so a mode
read from another file can be passed on as it is. Whether the permissions are kept depends on the driver, which SHALL say so.

#### Scenario: Copying a tree

- **GIVEN** a directory on one disk with the permissions 0755, and its mode as the disk reports it, which also says that it's a directory
- **WHEN** a directory is created on a local disk with that mode
- **THEN** it's created, with those permissions less what the process's umask takes away

### Requirement: A failed write is never a success

A call that couldn't do what it was asked SHALL return an error. Writing from a reader SHALL report a file that couldn't be created,
a reader that failed, a write that failed and a close that failed.

#### Scenario: A file that can't be created

- **GIVEN** a directory named `taken`
- **WHEN** a file named `taken` is written from a reader
- **THEN** the call returns an error

#### Scenario: A reader that fails halfway

- **WHEN** a file is written from a reader that fails after its first bytes
- **THEN** the call returns an error matching the reader's

### Requirement: What a driver can't do fails as unsupported

An operation a driver's storage has no way to do SHALL fail with an error matching `errors.ErrUnsupported`, and SHALL never report
success.

#### Scenario: Changing an owner on storage that has none

- **GIVEN** a disk on a driver whose storage keeps no owners
- **WHEN** a file's owner is changed
- **THEN** the call fails with an error matching `errors.ErrUnsupported`

### Requirement: Creating exclusively tells who was first

Opening a file to create it exclusively, creating a single directory, and writing a file from a reader only if it's new SHALL fail
with an error matching `fs.ErrExist` when something is already there, and leave it unchanged. Of several callers at once, one SHALL
succeed.

#### Scenario: Ten callers, one file

- **WHEN** ten callers at once create `job.lock` exclusively
- **THEN** one succeeds, and nine fail with an error matching `fs.ErrExist`

### Requirement: A file opens as its flags say

The flags a file is opened with SHALL mean what they do for a file on a disk, alone and together. Creating SHALL leave what a file that's
there holds, and its mode. Truncating SHALL empty one that's opened to write, whether or not it may be created too. Appending SHALL hold
for a file that's also opened to read. A file opened only to read SHALL refuse a write, and one opened only to write a read.

#### Scenario: Opening a file that may not be there yet

- **GIVEN** `state.json`, which holds something
- **WHEN** it's opened to read and write, and to be created if it isn't there
- **THEN** it still holds what it held

#### Scenario: Reading a log and adding to it

- **GIVEN** a log opened to read and to append
- **WHEN** it's read from its start, and a line is then written
- **THEN** the line is at the log's end, and nothing before it has changed

### Requirement: A directory isn't a file

Reading a directory as a file, or opening one for writing, SHALL fail. Removing a directory that holds something SHALL fail and leave
it as it was.

#### Scenario: Reading a directory

- **WHEN** a directory's contents are read as a file's
- **THEN** the call fails, rather than return no bytes

#### Scenario: Removing a directory that isn't empty

- **GIVEN** the directory `reports` with one file in it
- **WHEN** `reports` is removed, and not with everything under it
- **THEN** the call fails and the file is still there

### Requirement: Doing it again changes nothing

Removing everything under a name that isn't there, and creating a directory with its parents when it's there already, SHALL succeed.
Removing everything under a symbolic link SHALL remove the link and never what it leads to.

#### Scenario: Removing a tree twice

- **WHEN** everything under `tmp` is removed twice
- **THEN** both calls succeed

### Requirement: Renaming replaces a file

Renaming a file over another SHALL replace it with no moment at which neither is there, so a file written under another name and then
renamed appears whole. Where the storage has no way to, it SHALL fail as unsupported and change nothing. Renaming a file over a
directory SHALL fail.

#### Scenario: Replacing a file under a reader

- **GIVEN** `feed.json`, which something reads over and over
- **WHEN** `feed.json.new` is written and renamed to `feed.json`
- **THEN** every read returns all of the old contents or all of the new

#### Scenario: A file replaced while it's open

- **GIVEN** a file that has been opened to read
- **WHEN** another is renamed over it, and the open one is then copied with `io.Copy`
- **THEN** the copy holds all of the old contents

#### Scenario: Renaming a file over a directory

- **WHEN** a file is renamed to the name of a directory
- **THEN** the call fails and both are still there

### Requirement: Renaming a directory moves all of it

Renaming a directory SHALL move everything in it. Renaming one over a file, over a directory that holds something, or into itself SHALL
fail and change nothing. Renaming one over an empty directory MAY replace it or fail, which depends on the driver.

#### Scenario: Two directories that both hold files

- **GIVEN** the directories `old` and `new`, each with a file in it
- **WHEN** `old` is renamed to `new`
- **THEN** the call fails, and both hold what they held

### Requirement: Renaming loses nothing

What's renamed to its own name SHALL stay as it was, whether the call succeeds or fails. What's renamed to another SHALL keep its mode,
where the driver keeps modes.

#### Scenario: A name that turns out to be the same

- **WHEN** `a.txt` is renamed to `a.txt`
- **THEN** it's there and holds what it held, whichever driver the disk is on

### Requirement: Appending never overwrites

A write to a file opened for appending SHALL go after everything the file holds by then, whoever wrote it.

#### Scenario: Two open at once

- **WHEN** a file is opened twice for appending, and `one` is written through the first and `two` through the second
- **THEN** the file holds `onetwo`

### Requirement: Listings are whole and in order

Listing a directory SHALL return everything in it, sorted by name. Listing it a few entries at a time through an open directory SHALL
return each entry once and then end with `io.EOF`.

#### Scenario: Three entries, one at a time

- **GIVEN** a directory with three entries
- **WHEN** it's opened and read one entry at a time
- **THEN** the first three reads each return another entry, and the fourth returns `io.EOF`

### Requirement: A pattern finds names or fails

Matching a pattern SHALL return the names it matches, in order, and none without an error when nothing matches. A malformed pattern, one
that leads above the root, and a directory that couldn't be read SHALL each return an error.

#### Scenario: Polling an inbox that can't be reached

- **GIVEN** a disk whose server has gone
- **WHEN** `inbox/*.csv` is matched
- **THEN** the call returns an error, and not an empty list

#### Scenario: A directory that isn't there

- **WHEN** `inbox/*.csv` is matched on a disk with no `inbox`
- **THEN** it returns no names and no error

### Requirement: What's known of a file is as it was

Asking about a file, and listing a directory, SHALL return sizes, modes and times as they were then, and those SHALL NOT change when a
file does. The two SHALL say the same of anything but a symbolic link, which a listing describes as itself.

#### Scenario: Waiting for a file to settle

- **GIVEN** a file's information, kept from before it grew
- **WHEN** the file is asked about again and the two sizes are compared
- **THEN** they differ, on the memory driver too

#### Scenario: Waiting for an inbox to settle

- **GIVEN** a listing of a directory, kept from before a file in it grew
- **WHEN** the directory is listed again and the file's two sizes are compared
- **THEN** they differ, whichever driver the disk is on

### Requirement: Walking doesn't follow symbolic links

Walking a tree SHALL visit everything in it in name order, and SHALL visit a symbolic link as itself, never what it leads to.

#### Scenario: A link to its own parent

- **GIVEN** a directory that holds a symbolic link to itself
- **WHEN** it's walked
- **THEN** the directory and the link are each visited once

### Requirement: Temporary files stay on the disk

A temporary file or directory SHALL be created on the disk, in the directory given, or in the disk's root when none is, and under a
name nothing else has.

#### Scenario: No directory given

- **WHEN** a temporary file is created on a local disk with no directory given
- **THEN** it's in the disk's root, and not in the operating system's temporary directory

### Requirement: The local driver stays in its root

A disk on the local driver SHALL keep its files under the directory its `root` names, and SHALL never read or write outside it, a
symbolic link that leads there included. A relative link that stays inside SHALL be followed. An absolute one SHALL be refused, even when
it leads to somewhere inside.

#### Scenario: A link that leads out

- **GIVEN** a symbolic link in the root to a directory outside it
- **WHEN** a file is read, and another written, through the link
- **THEN** both calls fail, and nothing outside the root changes

#### Scenario: A link that stays inside

- **GIVEN** `current`, a link in the root to the directory `2027` beside it, written as `2027`
- **WHEN** a file is read through `current`
- **THEN** it's the one in `2027`

### Requirement: A local root has to be there

The local driver SHALL fail startup when its `root` isn't an existing directory, and SHALL never create it, so a volume that isn't
mounted is noticed. A `root` with no leading slash SHALL be relative to the directory the app runs in.

#### Scenario: A volume that isn't mounted

- **GIVEN** the disk uploads on the local driver, whose root is a directory that doesn't exist
- **WHEN** the app starts
- **THEN** startup fails, naming uploads and the directory, and the directory isn't created

### Requirement: The memory driver keeps files in the process

A disk on the memory driver SHALL keep its files in the process, apart from every other disk's, and SHALL be empty each time the app
starts.

#### Scenario: Two disks in memory

- **WHEN** a file is written to one of two disks on the memory driver
- **THEN** the other doesn't have it

### Requirement: A disk is safe for concurrent use

A disk SHALL take calls from any number of goroutines at once, and opening the same name more than once SHALL give independent files. A
single open file needs the care an `os.File` does.

#### Scenario: Many writers on one disk

- **WHEN** a hundred goroutines each write a file of their own to one disk, and read it back
- **THEN** each reads what it wrote

### Requirement: Disks can be built by hand

An app without fx SHALL be able to build its disks from names and drivers, with the same rules for names, opening and closing.

#### Scenario: Without fx

- **WHEN** disks are built by hand over a memory driver named uploads, and started
- **THEN** a file written to uploads can be read back
