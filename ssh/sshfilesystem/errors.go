package sshfilesystem

import "errors"

// ErrConnectionLost is matched by a call on a disk, or on a file that was open, whose connection to the server was lost
// under it, or ended because the app stopped. The server may have done what was asked. A file that was open then stays
// lost, and the disk's next call connects again. The error never matches [io.EOF], so a copy that was cut off doesn't look
// complete.
var ErrConnectionLost = errors.New("sftp connection lost")

// emptyAnswerError is the error of a request that the server answered with OK and without what was asked for, which it
// names. It's no loss, no end and no refusal, and leaves open what was asked.
type emptyAnswerError string

// Error says what's missing.
func (e emptyAnswerError) Error() string {
	return "the server answered with no " + string(e)
}
