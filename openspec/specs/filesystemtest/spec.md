# filesystemtest Specification

## Purpose

Gives driver authors a suite that proves a driver keeps filesystem's contract, and gives an app's tests a disk that's ready to use.

## Requirements

### Requirement: The suite proves a driver's contract

The suite SHALL run a driver through a disk, as an app uses it, and SHALL fail the test, naming the case, for each promise of filesystem's
that the driver breaks: reading, writing and seeking files, with every function of `io`, names, modes, what's known of a file, missing and
existing things, directories, renaming, appending, listing, walking and concurrent use.

#### Scenario: Our own drivers pass

- **WHEN** the suite runs over the local, memory and sftp drivers
- **THEN** every case passes

#### Scenario: A driver that only says it removed a tree

- **WHEN** the suite runs over a driver whose removal of a tree returns no error and removes nothing
- **THEN** the case on removing a tree fails, and the others still run

#### Scenario: A driver whose listing never ends

- **WHEN** the suite runs over a driver that returns a directory's first entries on every read of it
- **THEN** the listing case fails within the suite's time limit, rather than run for ever

### Requirement: Links are checked where they can be made

The suite SHALL check what filesystem says of symbolic links on a driver whose filesystem can make one the way afero defines, and SHALL
report it as not checked on any other.

#### Scenario: Storage without links

- **WHEN** the suite runs over the memory driver, whose filesystem can't make a link
- **THEN** it passes, and its output says that links weren't checked

### Requirement: The suite takes a driver that can do less

The suite SHALL accept an operation that fails with an error matching `errors.ErrUnsupported`, among those not every storage has:
writing at an offset, truncating, appending, syncing, changing modes, owners and times, and replacing a file by renaming. It SHALL report
each as not supported, and SHALL fail for any other error and for an operation that reports success without doing it.

#### Scenario: Storage without offsets

- **GIVEN** a driver whose files refuse a write at an offset with `errors.ErrUnsupported`
- **WHEN** the suite runs over it
- **THEN** the suite passes, and its output says that writing at an offset isn't supported

#### Scenario: A write at an offset that does nothing

- **GIVEN** a driver whose files return no bytes written and no error for a write at an offset
- **WHEN** the suite runs over it
- **THEN** the case on writing at an offset fails

### Requirement: The suite proves opening and closing

The suite SHALL fail the test, naming the case, unless a driver works after the context it was opened with has ended, and can be opened
again after it was closed. Ending a call that's waiting is left to a driver's own tests, since only they can make one wait, and the
documentation SHALL say so.

#### Scenario: A driver that keeps the opening context

- **WHEN** the suite runs over a driver whose files fail once the context it was opened with has ended
- **THEN** the case on opening fails

### Requirement: Each case has a disk of its own

Each case SHALL run on a driver the caller's function returns for it, over an empty root, and SHALL close it when it ends. A call that
never returns SHALL fail its case within a limit the documentation states, and leave the other cases to run.

#### Scenario: A call that hangs

- **WHEN** the suite runs over a driver that never returns from opening a missing file
- **THEN** the cases that open one fail, and the rest run and pass

### Requirement: A test can have a disk in one line

A test SHALL be able to get a disk that's open, empty, its own and kept in memory, with nothing to configure, start or close.

#### Scenario: Code that takes a disk

- **WHEN** a test gets a disk, passes it to the code it tests and reads back what that wrote
- **THEN** it gets the file, and a parallel test with a disk of its own doesn't see it
