package sshfilesystem

import (
	"weak"

	"github.com/spf13/afero"
)

// Unread is what a part of a buffer starts with until it has been read.
const Unread = unread

// Holds returns how many bytes an open file has room for what it read ahead in.
func Holds(f afero.File) int64 {
	return f.(*file).holds.Load()
}

// Buffers returns what an open file that nobody uses at the moment reads ahead in, without keeping it, and the size of
// each.
func Buffers(f afero.File) map[weak.Pointer[byte]]int64 {
	buffers := map[weak.Pointer[byte]]int64{}

	for _, a := range []*ahead{&f.(*file).inOrder, &f.(*file).byOffset} {
		if size := cap(a.buffer); size > 0 {
			buffers[weak.Make(&a.buffer[:size][0])] = int64(size)
		}
	}

	return buffers
}
