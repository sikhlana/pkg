package sshfilesystem_test

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
)

func TestAnAnswerWithoutWhatWasAskedForFails(t *testing.T) {
	t.Parallel()

	lstat := func(name string) func(files afero.Fs, file afero.File) error {
		return func(files afero.Fs, _ afero.File) error {
			_, _, err := files.(afero.Lstater).LstatIfPossible(name)

			return err
		}
	}

	for what, tc := range map[string]struct {
		empty   byte   // the kind of request that's answered with a bare OK
		refused []byte // the ones that are refused, for the driver to look why
		call    func(files afero.Fs, file afero.File) error
	}{
		"Stat":                      {fxStat, nil, func(files afero.Fs, _ afero.File) error { return second(files.Stat("a.txt")) }},
		"LstatIfPossible":           {fxLstat, nil, lstat("a.txt")},
		"LstatIfPossible, its link": {fxReadlink, nil, lstat("dir")},
		"LstatIfPossible, the root": {fxStat, nil, lstat(".")},
		"Open":                      {fxStat, nil, func(files afero.Fs, _ afero.File) error { return second(files.Open("a.txt")) }},
		"Open, its handle":          {fxOpen, nil, func(files afero.Fs, _ afero.File) error { return second(files.Open("a.txt")) }},
		"Create, its handle":        {fxOpen, nil, func(files afero.Fs, _ afero.File) error { return second(files.Create("new")) }},
		"an exclusive file, its handle": {fxOpen, nil, func(files afero.Fs, _ afero.File) error {
			return second(files.OpenFile("new", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0))
		}},
		"Mkdir, what's in the way": {fxLstat, []byte{fxMkdir}, func(files afero.Fs, _ afero.File) error {
			return files.Mkdir("new", 0)
		}},
		"MkdirAll": {fxStat, nil, func(files afero.Fs, _ afero.File) error { return files.MkdirAll("dir/new", 0) }},
		"Chtimes": {fxStat, nil, func(files afero.Fs, _ afero.File) error {
			return files.Chtimes("a.txt", time.Time{}, time.Now())
		}},
		"Chmod, the parents": {fxStat, []byte{fxSetstat}, func(files afero.Fs, _ afero.File) error {
			return files.Chmod("dir/a.txt", 0o600)
		}},
		"Remove, what it is": {fxStat, []byte{fxRemove, fxRmdir}, func(files afero.Fs, _ afero.File) error {
			return files.Remove("dir")
		}},
		"RemoveAll, what it is": {fxLstat, []byte{fxRemove, fxRmdir}, func(files afero.Fs, _ afero.File) error {
			return files.RemoveAll("dir")
		}},
		"RemoveAll, its link": {fxReadlink, []byte{fxRemove, fxRmdir}, func(files afero.Fs, _ afero.File) error {
			return files.RemoveAll("dir")
		}},
		"Rename, what's moved": {fxLstat, []byte{fxRename, fxExtended}, func(files afero.Fs, _ afero.File) error {
			return files.Rename("a.txt", "dir")
		}},
		"a file's Stat": {fxFstat, nil, func(_ afero.Fs, file afero.File) error { return second(file.Stat()) }},
		"a file's Seek": {fxFstat, nil, func(_ afero.Fs, file afero.File) error { return second(file.Seek(0, io.SeekEnd)) }},
		"appending":     {fxFstat, nil, func(_ afero.Fs, file afero.File) error { return second(file.Write([]byte("x"))) }},
		"a directory's Stat": {fxStat, nil, func(files afero.Fs, _ afero.File) error {
			return second(files.(interface{ dir() afero.File }).dir().Stat())
		}},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			s := startServer(t)
			s.put(t, "a.txt", "alpha")
			require.NoError(t, os.Mkdir(filepath.Join(s.root, "dir"), 0o700))
			s.put(t, "dir/a.txt", "beta")

			files, _ := over(t, s)
			with := opened{Fs: files, directory: openFile(t, files, "dir", os.O_RDONLY)}
			file := openFile(t, files, "a.txt", os.O_WRONLY|os.O_APPEND)

			s.on(func(p packet) answer {
				if p.kind() == tc.empty {
					return agree
				}

				for _, kind := range tc.refused {
					if p.kind() == kind {
						return fail
					}
				}

				return serve
			})

			err := tc.call(with, file)
			require.ErrorContains(t, err, ": the server answered with no ")
			require.NotErrorIs(t, err, io.EOF)
			require.NotErrorIs(t, err, fs.ErrNotExist)
			require.NotErrorIs(t, err, fs.ErrExist)
			require.NotErrorIs(t, err, sshfilesystem.ErrConnectionLost)

			s.on(func(packet) answer { return serve })
			require.NoError(t, second(files.Stat("a.txt")))
			assert.Equal(t, 1, s.seen(), "the connection stays")
			assert.Equal(t, "alpha", s.held(t, "a.txt"))
			assert.Equal(t, "beta", s.held(t, "dir/a.txt"))
		})
	}
}

// opened is a filesystem with a directory of it that's open.
type opened struct {
	afero.Fs

	directory afero.File
}

func (o opened) dir() afero.File { return o.directory }

// LstatIfPossible is the filesystem's.
func (o opened) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	return o.Fs.(afero.Lstater).LstatIfPossible(name)
}

func TestARootThatsDescribedByNothingFailsToOpen(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.when(fxStat, agree)

	_, err := build(t, s.config(t), sshfilesystem.Settings{}, &logs{}).Open(t.Context())
	require.ErrorContains(t, err, "the server answered with no attributes")
	s.requireNoConnections(t)
}

func TestAListingThatsAnsweredWithNothing(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.Mkdir("dir", 0o700))
	s.put(t, "dir/a.txt", "alpha")

	// Without a handle, the server has nothing to list.
	s.when(fxOpendir, agree)
	require.Error(t, second(afero.ReadDir(files, "dir")))

	// pkg/sftp takes this for the listing's end, as it does the status that is one. What it's there for stays.
	s.when(fxReaddir, agree)
	require.Error(t, files.RemoveAll("dir"))
	assert.Equal(t, "alpha", s.held(t, "dir/a.txt"))
}
