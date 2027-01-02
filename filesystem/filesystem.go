// Package filesystem gives an app named disks to keep files on, each on a driver its operator chooses among those the
// code lists. A disk is an [*FS], which is an [afero.Fs] with afero's functions as methods, and gives names and mistakes
// the same meaning whichever [Driver] is beneath it: [Local], a directory, [Memory], or one from another module or the
// app.
package filesystem
