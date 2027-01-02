package sshfilesystem

import (
	"os"

	"github.com/pkg/sftp"
)

// client is pkg/sftp's client, for a server that answers OK and leaves out what was asked for. pkg/sftp returns no error then,
// and nothing that can be used. Each method here takes the place of pkg/sftp's, so none of the driver's calls gets by
// without the check. A listing can't be checked: pkg/sftp takes an OK there for its end.
type client struct{ *sftp.Client }

// handle is a file that pkg/sftp has open, for the same server.
type handle struct{ *sftp.File }

// checked returns info and err, what pkg/sftp returned, with an error when info is nil or has nothing in it.
func checked(info os.FileInfo, err error) (os.FileInfo, error) {
	if err != nil {
		return nil, err
	}

	if info != nil {
		if about, _ := info.Sys().(*sftp.FileStat); about != nil {
			return info, nil
		}
	}

	return nil, emptyAnswerError("attributes")
}

// Stat describes what's at a path, following a symbolic link.
func (c client) Stat(at string) (os.FileInfo, error) {
	return checked(c.Client.Stat(at))
}

// Lstat describes what's at a path, a symbolic link as itself where the server does.
func (c client) Lstat(at string) (os.FileInfo, error) {
	return checked(c.Client.Lstat(at))
}

// ReadLink returns where the symbolic link at a path leads.
func (c client) ReadLink(at string) (string, error) {
	to, err := c.Client.ReadLink(at)

	if err == nil && to == "" {
		return "", emptyAnswerError("target")
	}

	return to, err
}

// OpenFile opens the file at a path.
func (c client) OpenFile(at string, flag int) (handle, error) {
	file, err := c.Client.OpenFile(at, flag)

	if err == nil && file == nil {
		return handle{}, emptyAnswerError("handle")
	}

	return handle{File: file}, err
}

// Remove removes the file, the symbolic link or the empty directory at a path. When that's refused, pkg/sftp asks what's
// there and panics over an answer with nothing in it, by when nothing of its own is left undone.
func (c client) Remove(at string) error {
	var err error

	func() {
		defer func() {
			if recover() != nil {
				err = emptyAnswerError("attributes")
			}
		}()

		err = c.Client.Remove(at)
	}()

	return err
}

// Stat describes the file by its handle.
func (h handle) Stat() (os.FileInfo, error) {
	return checked(h.File.Stat())
}
