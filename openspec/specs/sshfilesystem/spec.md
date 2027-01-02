# sshfilesystem Specification

## Purpose

Keeps a filesystem disk's files on an SFTP server, over one SSH connection that the disk makes again when it's lost.

## Requirements

### Requirement: The operator names the server and the root

A disk whose `driver` is `sftp` SHALL take a `root`, the directory on the server its files are under, and a `client` section, which is
sshclient's own. Both SHALL be required, and every problem SHALL be reported at once, each under its full key. A `root` with no leading
slash SHALL be relative to the directory the server starts the user in.

#### Scenario: An incomplete section

- **GIVEN** the disk uploads with `driver: sftp`, no `root` and a `client` section with no user
- **WHEN** something asks for uploads
- **THEN** the app fails to build, naming `filesystem.uploads.sftp.root` and `filesystem.uploads.sftp.client.user`

### Requirement: Opening proves the server and the root

A disk in use SHALL connect as the app starts, within the time startup has, and SHALL fail startup, naming the disk, when the server
can't be reached or trusted, doesn't offer SFTP, doesn't answer, or has no directory at `root`. It SHALL never create the root.

#### Scenario: A root that isn't there

- **GIVEN** a server with no directory at the configured root
- **WHEN** the app starts
- **THEN** startup fails, naming the disk and the root

#### Scenario: A server that stops answering

- **GIVEN** a server that lets the user in and then never answers the request for SFTP
- **WHEN** the app starts
- **THEN** startup fails once the connect timeout has passed, and the connection is closed

### Requirement: A disk keeps filesystem's contract on a server

A disk on the sftp driver SHALL keep every promise filesystem makes for a disk, translating the server's answers where they say less, such
as the one answer OpenSSH gives for both an existing name and a full directory. The one exception is a server that ignores the request to
append, where clients that append to one file at once MAY overwrite each other.

#### Scenario: Creating over an existing file

- **GIVEN** an OpenSSH server, which answers only that the request failed
- **WHEN** a file that exists is created exclusively
- **THEN** the error matches `fs.ErrExist`

#### Scenario: A server that can't replace a file

- **GIVEN** a server without OpenSSH's extension for renaming over a file
- **WHEN** a file is renamed over another
- **THEN** the call fails with an error matching `errors.ErrUnsupported`, and both files are as they were

#### Scenario: A server that leaves appending to the client

- **GIVEN** a server that ignores the request to open a file for appending and writes where it's told
- **WHEN** something is written to a file that was opened for appending and already holds something
- **THEN** it goes after what the file held

#### Scenario: A server that can't sync

- **GIVEN** a server without OpenSSH's extension for it
- **WHEN** a file is synced
- **THEN** the call fails with an error matching `errors.ErrUnsupported`

### Requirement: A lost connection is made again when it's needed

After the connection or its SFTP session is lost, the next call SHALL connect again, and calls made meanwhile SHALL wait for the same
attempt. Nothing SHALL connect in the background, and a call that was under way SHALL fail and never be sent again, since the server
may have acted on it. Each reconnect SHALL be logged with the disk's name and why the last connection ended.

#### Scenario: A server that drops idle sessions

- **GIVEN** a disk whose server has ended the session while nothing used it
- **WHEN** ten goroutines each read a file
- **THEN** all ten succeed, over one new connection

#### Scenario: A server that's still down

- **WHEN** a file is read after the connection was lost, and the server can't be reached
- **THEN** the read fails, saying why, and the next call tries again

### Requirement: A loss is told apart

A call that fails because the connection was lost under it SHALL return an error matching `ErrConnectionLost`, and so SHALL every later
use of a file that was open then. Neither SHALL match `io.EOF`, so a download or an upload that was cut off never looks complete.

#### Scenario: A download cut in half

- **GIVEN** a file being copied from the disk with `io.Copy`
- **WHEN** the connection is lost halfway
- **THEN** the copy fails with an error that matches `ErrConnectionLost` and not `io.EOF`

#### Scenario: An upload cut in half

- **GIVEN** a file being copied to the disk with `io.Copy`
- **WHEN** the connection is lost halfway, whether it's noticed by sending or by waiting for an answer
- **THEN** the copy itself fails with an error matching `ErrConnectionLost`, and not only closing the file

#### Scenario: The other side of a copy fails

- **GIVEN** a reader that fails with an error of its own, which wraps `io.EOF`
- **WHEN** it's copied to a file on the disk
- **THEN** the copy fails with the reader's error, which doesn't match `ErrConnectionLost`, and the connection stays

### Requirement: A dead server doesn't hold calls for ever

A call waiting on a server that has stopped answering altogether SHALL fail once sshclient's keepalive counts the connection as lost,
and every call still waiting SHALL end when the app stops.

#### Scenario: A server that vanishes

- **GIVEN** a keepalive interval of one second, and a read waiting on a server that vanishes without closing the connection
- **WHEN** two intervals have passed
- **THEN** the read has failed with an error matching `ErrConnectionLost`

#### Scenario: Stopping under a stuck call

- **GIVEN** a server that answers keepalives and never the read it was sent
- **WHEN** the app stops
- **THEN** the read ends with an error, and the app stops in time

### Requirement: One bad call doesn't end the others

Calls and open files SHALL share one connection, and a name or a file the server refuses SHALL fail only its own call.

#### Scenario: A refused file beside a download

- **GIVEN** a file being downloaded
- **WHEN** another goroutine opens a file the server doesn't let it read
- **THEN** that call fails with an error matching `fs.ErrPermission`, and the download completes

#### Scenario: A directory where a file is

- **GIVEN** a file being downloaded, and another named `a.txt`
- **WHEN** the directory `a.txt` is created with all its parents
- **THEN** that call fails with an error that doesn't match `ErrConnectionLost`, and the download completes

### Requirement: Reading in order isn't held to one request at a time

Reading a file in order SHALL ask the server for more at a time as it goes on, whichever function does the reading, so a long round trip
doesn't set the speed. It SHALL ask for more only while what it asked for comes quickly, so that reading ahead never fills a slow link
until the keepalive takes the connection for lost. What's held SHALL stay within 1 MiB for an open file, and reading at scattered offsets
SHALL ask for no more than it was asked.

#### Scenario: A download over a slow link

- **GIVEN** a server 20ms away and a file of 8 MiB
- **WHEN** it's copied with `io.Copy` to a writer that takes 32 KiB at a time
- **THEN** it takes less than a second, where one 32 KiB request at a time would take five

#### Scenario: Any way of reading

- **GIVEN** a server 20ms away and a file of 1 MiB, in lines of 1 KiB
- **WHEN** it's read to its end with `io.ReadAll`, `io.CopyN`, `io.TeeReader`, `io.SectionReader`, `bufio.Scanner` and `http.ServeContent`,
  each on its own
- **THEN** each gets all of it in less than half a second, where a scanner would otherwise take five

#### Scenario: A link that's slow and works

- **GIVEN** a keepalive interval of one second, and a link that carries 200 KiB a second
- **WHEN** a file of several MiB is copied with `io.Copy`
- **THEN** all of it arrives over one connection

### Requirement: Reading ahead is never seen

What a file gives SHALL be what it would give without reading ahead: a write, a truncation or a seek through the same open file SHALL be
seen by the next read, and an error SHALL come only once everything that arrived before it has been read.

#### Scenario: A write between two reads

- **GIVEN** a file open to read and write, of which the first ten bytes have been read
- **WHEN** the next ten are written, and read after seeking back to them
- **THEN** the read gives what was written

#### Scenario: A loss while reading ahead

- **WHEN** the connection is lost after part of what a read asked for has arrived
- **THEN** reads give that part first, and then an error matching `ErrConnectionLost`

### Requirement: The server decides a new file's mode

The mode a caller gives when it creates a file or a directory SHALL NOT reach the server, whose own settings decide it. Changing a
mode afterwards SHALL be sent, and its failure returned.

#### Scenario: A server that refuses mode changes

- **GIVEN** a server that lets its user write files and refuses every change of mode
- **WHEN** a file is written with the mode 0600
- **THEN** the write succeeds
