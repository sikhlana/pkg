# Filesystem

[filesystem/README.md](../filesystem/README.md) says how an app declares its disks, how an operator puts each on a driver, and how to write a driver. [ssh/sshfilesystem/README.md](../ssh/sshfilesystem/README.md) says how to configure the one for SFTP, and [testing/filesystemtest/README.md](../testing/filesystemtest/README.md) how to prove one of your own. This page says why they make the promises they do. The full discussion, with its measurements, is in the [add-filesystem](../openspec/changes/archive/2027-01-02-add-filesystem/design.md) change.

## Drivers give an afero.Fs, and apps get a type of ours

[afero](https://github.com/spf13/afero)'s interface is what most Go code for swappable filesystems is written to, and a backend exists for nearly everything, so a driver is two short methods around one. What afero doesn't have is one meaning for a name or a mistake: its backends disagree on a missing parent, a full directory and what an error matches. So apps get `filesystem.FS`, which settles names before a driver sees them, and a driver has a contract to keep.

Embedding `afero.Afero` would have given the disk afero's functions for nothing. It would also have given it two that lose a file without a word and one that panics, and `Glob`, which returns nothing for a directory it couldn't read, so an app polling an inbox would take an outage for an empty one. So each function is a method of its own, and the ones that hid an error are written here.

An open file is the driver's own, with nothing around it, since `io.Copy` and `net/http` look for quicker ways of copying on the file itself.

## Names are settled once, for every driver

A driver gets a name relative to the root, cleaned, and without a leading slash, whatever the app wrote. Climbing above the root is refused rather than cut off there, which would turn a mistake into another file's name. An empty name is refused too: a directory name that came out empty would otherwise remove everything. Cleaning goes by the text, so `a/../b` is `b` even where `a` is a link. One rule on every driver matters more than a link in the middle of a name.

A name needn't be UTF-8. A partner's server can hold one that isn't, and a file that shows in a listing should open. A NUL byte is refused, because OpenSSH ends the whole SFTP session over one, for everybody on it.

A new file's mode is cut to its permissions, since a directory refuses the rest and memory ignores it, and copying a tree with each file's own mode would pass in a test and fail on a disk.

## One owner opens the disks

Every disk an app asked for opens as it starts, all at once, because a server can take 10 seconds to answer and the start hooks have 15 between them. The first that fails ends the others. Whoever uses a disk asks for it in its constructor, so the disks open before its start hook and close after its stop hook, and a last write still goes through. A hook in each driver would have opened disks nobody uses and left the order to chance.

The context a driver opens with ends as soon as the app has started. It bounds connecting and nothing later, so a driver that needs one for longer makes its own.

## A local disk is an os.Root

`os.Root` keeps a symbolic link from leading out of the directory, where afero's `BasePathFs` compares names and follows it. Checking links beside that would be two steps with a moment in between. The price is that an absolute link is refused even when it leads back inside, so links have to be relative.

A root that isn't there fails startup. Creating it would hide a volume that didn't mount, and the app would write to the container's own disk until it restarts.

## Memory refuses what a disk would

afero's memory filesystem accepts a good deal that a disk refuses: it makes missing parents, removes a directory that isn't empty and leaves its files behind, renames a file over a directory, and returns information that changes with the file. A test on it says nothing about production then. So it's wrapped, and each call is checked first against what a directory would allow. A filesystem of our own would be more to own, and a temporary directory needs a writable disk, which a container with a read-only root doesn't have.

## SFTP says what the server didn't

An SFTP server's answers are few. OpenSSH says only that it failed when a file is there already, when a directory isn't empty and when a rename would replace a file, and says that nothing is there when a directory is renamed over a file. Another server says only that it failed for a name under a file. So where a refusal to open, create, rename or remove something could mean one of those, the driver looks at what's there, and its error says which. That costs a request or two, and only for a call that failed. A file that was in the way of a new one can be gone by then, as a lock is that its owner has just given up. The driver then asks for its own again, five times at most, since a server that's out of room answers the same. A refusal that nothing explains is passed on as it is.

**A loss is never an end.** pkg/sftp's error for a session that was cut off matches `io.EOF`, and a download that stopped halfway would look complete. So everything that isn't an answer of the server's, or a mistake of the caller's, becomes `ErrConnectionLost`, without the original inside. It goes by what the error is and not by whether the session has ended: a send can fail just before that's noticed, and a real end can come just before a loss.

**One connection, made by whoever needs it**, for the reasons [docs/dialer.md](./dialer.md#one-ssh-connection-made-by-whoever-needs-it) gives. One thing differs: a dial that finds the connection lost tries again, and a call on a disk doesn't. A dial that failed did nothing, and a rename or a removal may have been done.

**Reading in order reads ahead**, because a reader would otherwise wait for a round trip for each part: 1 MiB in lines took 5.9 seconds with one of 20ms, and now takes under 0.2. It starts small and doubles, so a file whose first bytes are all that's wanted costs one request. It halves again when a part is long in coming, because then the link sets the speed and not the round trip, and what's on the way would hold up the answer to a keepalive until a healthy connection was taken for a dead one. A `bufio.Reader` would do as much, and the caller would have to know, and it can't seek. A file holds 1 MiB at most, for reading in order and at offsets together, and the one that isn't being read makes room for the other.

**`io.Copy` reads ahead like everything else.** pkg/sftp has a quicker way for that alone, which holds on to the file until the copy is done, through every write to the other side. A copy from one part of a file to another would never end, and nor would closing a file whose reader went away. Without it, 64 MiB over 20ms take 2 seconds and not 1.4, and nothing changes on a short link.

**A short answer isn't the end, and no data isn't an answer.** pkg/sftp sends many requests at once and takes the first that comes back short for the last, which cuts a file short on a server that answers less than it's asked for. The driver goes on from the end of the short part until the server says that there's no more. A server can also answer a read with "OK" and nothing else, as rclone's does for a file that's open to write as well. pkg/sftp takes that for a part that came, and whatever was in the buffer would pass for the file. So the driver marks each part of a buffer before it's filled, and a read that got neither data nor an error fails. Any other call fails as well when the answer is "OK" and lacks what was asked for, such as a file's size.

**What's said to be a directory is read as a link first.** ProFTPD describes a link to a directory as the directory, even when it's asked about the link itself. Going by that, `Walk` would go into it, for ever when it leads to a directory above, and `RemoveAll` of the link would empty the directory. Reading it as a link settles it, and costs a walk one more request for each directory. `RemoveAll` also asks for the name to be removed first, as `os.RemoveAll` does, and looks further only when that's refused. Inside a directory it goes by the listing, as `WalkDir` does, since checking each entry would cost a request. Every server tried lists a link as a link.

**Uploads send 32 KiB and wait.** Sent together, one part that failed would leave a hole in a file of the right length. The mode isn't sent either: that's a second request, which servers that only take files refuse, and a refusal would have to fail the write or be hidden. Keeping links inside the root is the server's to do, since the client can't see where one leads before the server follows it.

## A suite proves a driver

Code written against one disk runs on another only when both keep the whole contract, and most afero backends don't. `filesystemtest.Conformance` runs a driver through a disk, as an app uses it, with each function of `io` that takes a reader or a writer, each mix of flags, names that look like patterns, a directory of more files than storage lists at a time, and callers that meet at one name. It's tested with drivers that each break one promise, and with good ones that are slow, can do less, or keep the contract in a way of their own.

What storage can't do, it may say: an operation that fails as unsupported passes, and is named in the output. One that reports success without doing it never does.
