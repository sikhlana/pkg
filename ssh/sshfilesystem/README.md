# ssh/sshfilesystem

The sftp driver for [filesystem](../../filesystem/README.md): keeps a disk's files on an SFTP server, over one SSH connection that everything using the disk shares and that the next call makes again once it's lost. A copy that's cut off never looks complete, and reading in order doesn't wait for a round trip at a time.

## Configuration

A disk's sftp section names the directory its files are in, and holds [sshclient](../sshclient/README.md)'s Config: the same keys, checks and files as for any other SSH client. Its README says how to list a server's host key and how to use an agent.

| Field | Type | Description |
|-------|------|-------------|
| root | string | The directory on the server the disk's files are in. Required. It has to be there as the app starts, and is never created. One with no leading slash is relative to the directory the server starts the user in. |
| client.addrs | list of strings | The server's host:port addresses, tried in turn until one connects. Required. |
| client.user | string | The user to authenticate as. Required. It needs SFTP, and nothing else. |
| client.key | configvalue.Bytes | The private key in PEM, inline or a file: URI. Required unless agent_socket_path is set. |
| client.passphrase | configvalue.String | Opens an encrypted key, inline or a file: URI. |
| client.agent_socket_path | string | The Unix socket of an SSH agent. |
| client.known_hosts_file | string | The path of an OpenSSH known hosts file. Required unless insecure_ignore_host_key is on. |
| client.insecure_ignore_host_key | bool | Accepts any host key. For development only. |

```yaml
filesystem:
  uploads:
    driver: sftp
    sftp:
      root: /srv/uploads
      client:
        addrs: [files.example.com:22]
        user: app
        key: file:///var/run/secrets/files/id_ed25519
        known_hosts_file: /etc/ssh/ssh_known_hosts
```

A problem is reported under its own key, such as `filesystem.uploads.sftp.root`, by the first that asks for the disk. The key and the known hosts file are read for each connection, so a rotated one is used by the next, and not before.

**The server decides the mode of a new file.** The one an app gives isn't sent, so the server's umask applies, and a file written with the mode 0600 may be one that others on the server can read. Chmod is sent, and fails when the server refuses, as servers that only take files often do. Call it where it matters, or set the server's umask.

**Only the server can keep a link from leading out of the root.** The driver names files under the root, and the server follows a symbolic link wherever it leads. OpenSSH confines a user with a directory that root owns, and the disk's root is then a path inside it:

```
Match User app
	ChrootDirectory /srv/app
	ForceCommand internal-sftp
```

The connect timeout and the keepalive interval aren't operator config: they're the developer's Settings, one set for all of the app's sftp disks. A negative one fails startup, whether or not a disk is on sftp.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Registers the sftp driver with filesystem, as sftp for a disk's driver key to choose. Takes sshclient's Provider from the graph, so the app lists sshclient's Module too, and the app's *slog.Logger when it has one. |
| Config | A disk's sftp section: Root and Client. |
| Config.Root | The directory on the server the disk's files are in. |
| Config.Client | Where the disk connects, as whom, and which servers it trusts: sshclient's Config. |
| Config.Validate | Returns every problem with the section, each under its key. |
| Settings | The developer settings of all the app's sftp disks: sshclient's Settings, embedded. Zero fields mean sshclient's defaults. |
| WithSettings | Supplies the app's Settings. |
| AsSettings | Annotates a Settings value, or a constructor returning one, to provide the app's Settings. Panics on anything else. |
| New | Returns the Driver of a disk, by its name, from its Config, the Settings and the Params, for filesystem.New. Connects nothing. Fails with every problem with the Config, each under its key, and with the Settings'. |
| Params | New's input beside the disk's own. |
| Params.Provider | sshclient's Provider, which connects to the server. |
| Params.Logger | Receives a record of each reconnect. Nil discards them. |
| Driver | The sftp driver: a disk's files on an SFTP server, as filesystem's Driver. |
| Driver.Open | Connects to the server, starts SFTP and looks for the root. Fails when the server can't be reached or trusted, doesn't offer SFTP or doesn't answer, and when the root isn't a directory that's there. |
| Driver.Close | Ends an attempt to connect, and the connection with every call and file on it, by the time its context ends. |
| ErrConnectionLost | A call, or a use of a file that was open, whose connection was lost under it, or ended as the app stopped. Never matches io.EOF. |

## Usage

### Standalone

Without fx, build a Driver for each disk and give them to filesystem.New:

```go
connect := sshclient.NewProvider(sshclient.ProviderParams{Logger: logger})

uploads, err := sshfilesystem.New("uploads", cfg, sshfilesystem.Settings{}, sshfilesystem.Params{
	Provider: connect,
	Logger:   logger,
})
if err != nil {
	return err
}

disks, err := filesystem.New(filesystem.Params{
	Lifecycle: lc,
	Drivers:   map[string]filesystem.Driver{"uploads": uploads},
})
```

### With fx

List the Module beside sshclient's and filesystem's, and give the app's struct of driver sections an sftp field. Code that uses the disk doesn't change:

```go
type DiskDrivers struct {
	SFTP sshfilesystem.Config `mapstructure:"sftp" validate:"-"`
}

fx.Options(
	sshclient.Module,
	filesystem.Module,
	filesystem.ProvideDisk("uploads"),
	filesystem.ProvideLocal(),
	sshfilesystem.Module,
	sshfilesystem.WithSettings(sshfilesystem.Settings{
		Settings: sshclient.Settings{KeepAliveInterval: 5 * time.Second},
	}),
	filesystem.ProvideConfig(func(c AppConfig) filesystem.Config[DiskDrivers] { return c.Filesystem }),
)
```

With local listed too, `driver: local` in development keeps the same files in a directory. The Settings are optional.

### Losing the server

A server that restarts, or that drops an idle session, ends the connection. The next call on the disk makes another and succeeds, and calls made at once share the one attempt. Nothing reconnects in the background.

**A call that was under way fails, and isn't sent again**, since the server may have done what it was asked. Its error matches ErrConnectionLost, and so does every later use of a file that was open then: open it again. The error never matches io.EOF, so io.Copy of half a file fails. Whether to try again is for the caller, who knows if doing it twice does harm:

```go
_, err = io.Copy(file, r.Body)

if errors.Is(err, sshfilesystem.ErrConnectionLost) {
	// What's there is part of a file. It went under a name of its own, so nobody has read it.
}
```

**While the server can't be reached each call tries, and fails saying why.** A server that refuses connections fails it at once. One that says nothing holds it for the ConnectTimeout, 10 seconds by default, for each address, and once more when it lets the app in and then doesn't start SFTP. An error from connecting matches none of fs's, so a key file that's gone isn't taken for a file on the disk that is. Exists, DirExists and RemoveAll of a name inside a directory look at the directory after an error, so they wait for two attempts.

**A server that vanishes without a word takes longer.** Nothing ends the connection until a keepalive goes unanswered, which is noticed within two KeepAliveIntervals: 30 seconds by default. Every call waiting on it fails then. A server that answers keepalives and never the call holds its caller until the app stops.

### Sharing one connection

Everything that uses a disk goes through one TCP connection: a large copy slows the other calls, and a loss ends them all. To keep two apart, declare two disks with the same section. Each has a connection of its own.

A named pipe isn't opened to read: with os.O_RDONLY alone, as Open has it, that fails with an error matching errors.ErrUnsupported, since OpenSSH would answer nobody until somebody writes to the pipe. Opening one to write, or with os.O_CREATE, isn't caught, and holds up the disk until somebody is at the other end.

### How fast it is

Each request is a round trip, so over a long link what counts is how many go at once.

**Reading in order reads ahead.** A file asks for 32 KiB at first, and for twice as much each time it needs more, up to about 1 MiB, whichever function reads it: io.Copy, io.ReadAll, bufio.Scanner, http.ServeContent, or io.SectionReader by its offsets. A seek forward within what it holds keeps the rest, so listing a tar file of small entries is as quick. An open file holds at most 1 MiB, which reading it in order and at offsets share, and nothing once it has been read to its end or closed, so a hundred downloads at once can hold 100 MiB. Reads at scattered offsets ask for what they're given.

**On a slow link it asks for less.** The answer to a keepalive waits behind whatever is on the way, and after a KeepAliveInterval without one the connection is counted as lost. So a file asks for more only while the last part came within a quarter of that, and for half as much when it took longer. What's read into a large buffer isn't held back: ReadFile, io.ReadFull and the like have up to 1 MiB on the way at once, and fail each time on a link that takes longer than a KeepAliveInterval for that. That's below about 70 KiB a second with the default of 15 seconds, and below 200 with 5. Set a longer one there, and also where 32 KiB for each file that's read at once takes that long.

**What another client writes meanwhile can be missed**, by as much as a file holds. What's written through the same open file never is. To follow a file that grows, open it again.

**Writing waits for each 32 KiB**, so an upload is slower than a download: 8 MiB took about 6 seconds with a round trip of 20ms, where reading it back took less than half of one. Sending the parts together would be quicker, and when one failed it would leave a hole in a file of the right length. io.Copy to a file fills each request however little its source gives at once; a loop of small writes sends each as it is, so put a bufio.Writer around the file.

### Appending from two clients

A file opened with O_APPEND asks the server to append, and OpenSSH does, so nobody's write is lost. A server that ignores it writes where it's told, which is the end of the file when the driver last looked. There, two clients that append at the same moment can overwrite each other.

### Changing a file's times

Chtimes leaves a time that's zero as it is, as the os package's does, except that it loses its fraction of a second: SFTP sends both times or neither, in whole seconds, so the one that's left alone is sent back. It has them from 1970 to 2106. A time outside those fails with an error matching errors.ErrUnsupported, and neither time is changed.

### Writes that have to be on disk

SFTP can't have each write be on the server's disk as it returns, so opening a file with os.O_SYNC fails with an error matching errors.ErrUnsupported. Call Sync once it's written instead. That takes an extension of OpenSSH's, and fails the same way on a server without it.

### Other servers

OpenSSH is the server the driver is tested with in full. Servers differ in small ways, and an app that relies on another one can see what it keeps by running [filesystemtest](../../testing/filesystemtest/README.md)'s Conformance over a disk on it, in a directory made for that.

On ProFTPD 1.3.9g, making a directory over one that's there, or over a file, is reported as done though nothing changes, so Mkdir can't tell there who was first. Creating a file with O_EXCL can.

[pkg/sftp](https://github.com/pkg/sftp), which the driver is built on, says that AWS Transfer doesn't open a file to read and write at once. That hasn't been tried here. Create and TempFile ask for it, so they would fail there. WriteFile, WriteReader, SafeWriteReader and OpenFile with O_WRONLY don't.

### Logging

A disk that connects again after a loss logs one record at Info, `sftp connection made again`, with its name as `disk` and why the last connection ended as `error`. sshclient logs its own records, such as a keepalive that went unanswered, with the disk's name as `client`. No record or error holds a key or a passphrase, and a call's error names a file as the disk does, never by its path on the server.
