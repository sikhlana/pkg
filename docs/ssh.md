# SSH

[ssh/sshclient/README.md](../ssh/sshclient/README.md) says how to connect to a server, run commands on it and open connections through it. This page says why the module makes the promises it does. The full discussion, with its measurements, is in the [add-sshclient](../openspec/changes/archive/2027-01-01-add-sshclient/design.md) change.

## Connecting is bounded as a whole

golang.org/x/crypto/ssh takes no context for a handshake, and its timeout covers the TCP connection alone, so a server that accepts and then says nothing hangs it. The module runs the handshake in a goroutine and returns as soon as the attempt's timeout or the caller's context ends, leaving the goroutine to clean up after itself. Closing the connection isn't enough to end it: a handshake can be waiting for an SSH agent on another socket, and closing a connection that runs through another SSH server doesn't end a read on it until that server answers. A deadline isn't either, since such a connection refuses them.

Any failure but one moves on to the next address, since that may be a healthy server whatever is wrong with this one. The exception is the operator's own agent, which would fail every address the same way. Which it was is decided where the failure happens and never from the error, because the function that opens the connection may be another SSH client that failed for a reason of its own.

## Keys are offered one at a time

x/crypto tries each authentication method once by name, and a key and an agent are both `publickey`, so given as two methods the second is never tried. Given as one list, a key that can't sign, such as one on an unplugged token, ends the method before the keys after it are offered. So the module offers each key as a method of its own. The configured key goes first, and only once when the agent holds it too, because servers count every offer and cut a client off after a few.

An agent that can't be reached fails the call even when there's a key. It was configured, and carrying on without it turns up later as an unexplained refusal.

## A host key is checked against the address's own lines

x/crypto's known hosts check says whether a key is listed, but doesn't ask the server for a type that is, so a server with several keys can present one that isn't listed and look like a changed host. It and skeema/knownhosts also accept more than the file says in a few cases: a key listed for port 22 on another port when the file has any pattern, and an authority's key presented as the server's own. So the module takes the address's lines from skeema/knownhosts, asks only for algorithms that can prove one of them, leaves out every SHA-1 one, and compares what the server presents with those lines itself. An address with no line fails before anything is dialled, which also keeps x/crypto's default algorithms, SHA-1 among them, from applying.

Two choices follow OpenSSH. A certificate that isn't accepted doesn't stop a server whose own key is listed, since the server has proved it holds that key. Certificates are asked for before plain keys, so a server with a valid certificate isn't refused over an outdated line.

Turning checks off is possible because the alternative for a host that's created anew each time is a tool with its own SSH code. It's off by default, logged on every connection, and refused beside a known hosts file, which would otherwise look like protection while never being read.

## A client says how it ended, by asking the server

When a connection drops, x/crypto ends whatever was using it before it says that the connection is gone, and ends a stream with the same `io.EOF` as a normal end. Output cut in half then looks complete, and so does a tunnelled download. sshd sends a program's exit status before the rest of its output, so even a status of 0 doesn't prove that all of it arrived.

So when something ends in a way a lost connection could explain, the module sends a keepalive request and waits. An answer shows that the connection is up and the end was real; anything else ends the client as lost. That costs one round trip at the end of a tunnelled stream, and of a command whose output the caller takes. Waiting a moment for the loss to show would be a guess at how long that takes. Requests asked for together share one, since x/crypto sends them one at a time and a queue of them could outlast the client's own keepalive and close a healthy connection.

A client that runs through another has why that one ended inside its own error, `ErrClosed` included. That's why x/crypto's errors are matched bare in the code, and never searched for down a chain: further down, they're about another connection.

## Tunnelled connections behave like TCP ones, except for deadlines

What `DialContext` returns is x/crypto's connection behind a wrapper, because `net.Conn` promises things x/crypto's doesn't keep. Several writes at once are allowed, and x/crypto would mix their data up, so writes take turns. Several reads at once are too, and only one would be woken at the end, so reads take turns as well. A write after the other side has closed fails with `syscall.EPIPE` rather than `io.EOF`, which `io.Copy` takes for success. Closing never waits for the link, since a connection without deadlines is cancelled by closing it, and a write that's blocked returns at the same moment. That last promise means handing each packet over in a copy, by a goroutine, which costs a few microseconds.

Deadlines are left out. They need a wrapper with buffers and timers of its own, which a command runner has no use for. [ssh/sshdialer](../ssh/sshdialer/README.md) has that wrapper, for the database drivers, brokers and HTTP clients that do, and [docs/dialer.md](./dialer.md#what-comes-through-ssh-is-wrapped) says how it works.

## What would end everyone's connection is refused

A client is shared, and OpenSSH ends the whole connection over a command line or host name with a NUL byte in it, or one too long for an SSH packet. So the module refuses those before sending anything. The longest command line, 256,000 bytes, is just under what OpenSSH was measured to take.

## A cancelled command is stopped, and closing waits for it

Closing a session doesn't stop its program, so a command whose context ends is sent SIGTERM first. The signal waits until the server has said it started the command: sshd sends it to the program's process group, which doesn't exist before that, and an early signal is lost. `Run` itself doesn't wait for any of this.

A program that cancels its work and exits would close the client before the signal had been handled, and leave its commands running. So `Close` waits, for 2 seconds at most, until the server has answered a request sent after the signal. Waiting only until the signal was sent isn't enough: closing a socket with output still unread resets the connection, and sshd then stops without reading what came before.

There's no second signal for a program that missed the first. One that takes a moment to shut down would get both, and many programs take the second for "quit now".

## The caller's reader and writers

`Run` promises never to touch a writer once it has returned, so the caller can read a buffer straight away. Keeping that means waiting for a write in progress, however long it takes. It doesn't wait for a read in progress, which may be a person typing, so that read can outlive it.

A writer that fails stops the command, since x/crypto stops reading there and the program would block for good once the connection's window was full. A writer that returns a wrong count is taken for one that failed, for the same reason.

When a command is given up, the end of its input is held back until the signal has been sent. A reader often ends with what ended the command, as a request's body does, and the program would otherwise take half an upload for the whole.

## Nothing over x/crypto, and no SFTP

[goph](https://github.com/melbahja/goph) wraps x/crypto's client as well, but its handshake isn't bounded, its commands aren't quoted, and a cancelled one is left running. Without those, what's left of it is SFTP, which is pkg/sftp underneath. An app that never copies a file shouldn't carry either, so the module has neither. pkg/sftp takes the client `SSH()` returns, and [ssh/sshfilesystem](../ssh/sshfilesystem/README.md) is that, as a module of its own: a disk on an SFTP server, whose connection is made again when it's lost. [docs/filesystem.md](./filesystem.md#sftp-says-what-the-server-didnt) says what it adds to pkg/sftp.

The client has `SSH()` rather than embedding x/crypto's: `NewSession` and `Dial` would sit beside `Run` and `DialContext`, one autocompletion away, with none of their promises.
