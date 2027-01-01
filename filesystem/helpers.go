package filesystem

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/afero"
)

// tempAttempts is how many names a temporary file or directory is tried under. Two random names never meet by chance, so
// it only bounds a driver that says of every name that it's taken.
const tempAttempts = 10

// ReadFile returns what the named file holds.
func (f *FS) ReadFile(name string) ([]byte, error) {
	return afero.ReadFile(f, name)
}

// WriteFile writes data to the named file, replacing what it held, or creating it with the permission bits of perm. It
// fails when the parent directory isn't there. Another reader can see the file before it's whole: write one under
// another name and [FS.Rename] it for that not to happen.
func (f *FS) WriteFile(name string, data []byte, perm os.FileMode) error {
	return afero.WriteFile(f, name, data, perm)
}

// WriteReader writes what r gives to the named file, replacing what it held, or creating it, with the mode 0666, and every
// missing parent, with 0777. It reports a file that couldn't be created, a reader or a write that failed, and a close
// that did. What was written before a failure stays.
func (f *FS) WriteReader(name string, r io.Reader) error {
	return f.writeReader(name, r, os.O_TRUNC)
}

// SafeWriteReader is [FS.WriteReader] for a file that isn't there yet. When something is, it fails with an error matching
// [fs.ErrExist] and leaves it as it was; of several callers at once, one succeeds. What was written before a failure
// stays, so the next call fails until it's removed.
func (f *FS) SafeWriteReader(name string, r io.Reader) error {
	return f.writeReader(name, r, os.O_EXCL)
}

// writeReader writes what r gives to the named file, which it creates, with its parents, or opens as flag says.
func (f *FS) writeReader(name string, r io.Reader, flag int) error {
	_, cleaned, err := f.at("open", name)
	if err != nil {
		return err
	}

	if parent := path.Dir(cleaned); parent != root {
		if err = f.MkdirAll(parent, 0o777); err != nil {
			return err
		}
	}

	file, err := f.OpenFile(cleaned, os.O_WRONLY|os.O_CREATE|flag, 0o666)
	if err != nil {
		return err
	}

	_, err = io.Copy(file, r)

	return errors.Join(err, file.Close())
}

// ReadDir describes everything in the named directory, sorted by name.
func (f *FS) ReadDir(name string) ([]os.FileInfo, error) {
	return afero.ReadDir(f, name)
}

// Exists reports whether something is at name, following a symbolic link. A name under a file is one where nothing is.
// An error means that it couldn't be told.
func (f *FS) Exists(name string) (bool, error) {
	_, err := f.Stat(name)

	if err != nil && !f.absent(name, err) {
		return false, err
	}

	return err == nil, nil
}

// DirExists reports whether a directory is at name, as [FS.Exists] does.
func (f *FS) DirExists(name string) (bool, error) {
	info, err := f.Stat(name)

	if err != nil && !f.absent(name, err) {
		return false, err
	}

	return err == nil && info.IsDir(), nil
}

// IsDir reports whether what's at name is a directory. It fails when nothing is there, which [FS.DirExists] doesn't.
func (f *FS) IsDir(name string) (bool, error) {
	return afero.IsDir(f, name)
}

// IsEmpty reports whether the named directory holds nothing, or the named file no bytes. It fails when nothing is there.
func (f *FS) IsEmpty(name string) (bool, error) {
	info, err := f.Stat(name)
	if err != nil {
		return false, err
	}

	if !info.IsDir() {
		return info.Size() == 0, nil
	}

	dir, err := f.Open(name)
	if err != nil {
		return false, err
	}
	defer dir.Close()

	names, err := dir.Readdirnames(1)

	switch {
	case len(names) > 0:
		return false, nil
	case err == io.EOF: //nolint:errorlint // The end is io.EOF itself. An error that wraps it is a listing cut short.
		return true, nil
	default:
		return err == nil, err
	}
}

// Walk calls fn for what's at name and, when that's a directory, for everything under it in name order, as
// [filepath.Walk] does. A symbolic link is visited as itself, never what it leads to, on a driver that can tell one. fn is
// given each failure to read something, and decides whether the walk goes on. Unlike filepath's, it visits a directory
// that can't be read twice, as [filepath.WalkDir] does: first without an error, since it hasn't been read yet, and then
// with the one reading it gave.
func (f *FS) Walk(name string, fn filepath.WalkFunc) error {
	err := afero.Walk(f, name, fn)

	// afero's returns what fn ended the walk with, where filepath's and afero's own WalkDir return nothing.
	if err == filepath.SkipDir || err == filepath.SkipAll { //nolint:errorlint // As filepath compares them.
		return nil
	}

	return err
}

// WalkDir is [FS.Walk] with an [fs.DirEntry] for each thing it visits, as [filepath.WalkDir] is.
func (f *FS) WalkDir(name string, fn fs.WalkDirFunc) error {
	return afero.WalkDir(f, name, fn)
}

// Glob returns the names that match pattern, sorted, relative to the disk's root, and none without an error when nothing
// does. Each element of pattern is matched as [path.Match] does. A malformed pattern fails with an error matching
// [path.ErrBadPattern], one that leads above the root with one matching [fs.ErrInvalid], and a directory that couldn't be
// read with its error, so nothing found is never mistaken for nothing there. What isn't there is left out.
//
// A pattern fails when it has to look inside a directory that can't be read, or past a symbolic link that can't be
// followed, whatever else it matches. A link whose target is missing counts as not there when it's looked past. The last
// element matches a link by its own name, wherever it leads.
func (f *FS) Glob(pattern string) ([]string, error) {
	cleaned, ok := clean(pattern)

	if !ok {
		return nil, &fs.PathError{Op: "glob", Path: pattern, Err: fs.ErrInvalid}
	}

	elements := strings.Split(cleaned, "/")

	for _, element := range elements {
		if _, err := path.Match(element, ""); err != nil {
			return nil, &fs.PathError{Op: "glob", Path: pattern, Err: err}
		}
	}

	// matches are the names that match the elements so far. Those an element without a wildcard gave may not be there.
	matches, listed := []string{root}, false

	for _, element := range elements {
		if listed = strings.ContainsAny(element, `*?[\`); !listed {
			for i := range matches {
				matches[i] = path.Join(matches[i], element)
			}

			continue
		}

		var found []string

		for _, dir := range matches {
			names, err := f.matching(dir, element)
			if err != nil {
				return nil, err
			}

			found = append(found, names...)
		}

		matches = found
	}

	if !listed {
		return f.present(matches)
	}

	slices.Sort(matches)

	return matches, nil
}

// matching returns the names in the directory dir that match element, or none when dir isn't a directory or isn't there.
func (f *FS) matching(dir, element string) ([]string, error) {
	names, err := f.namesIn(dir)
	if err != nil {
		if f.absent(dir, err) {
			return nil, nil
		}

		return nil, err
	}

	var found []string

	for _, name := range names {
		if matches, _ := path.Match(element, name); matches { // The element was checked before anything was listed.
			found = append(found, path.Join(dir, name))
		}
	}

	return found, nil
}

// namesIn returns the names of everything in dir, or none when it isn't a directory.
func (f *FS) namesIn(dir string) ([]string, error) {
	info, err := f.Stat(dir)

	if err != nil || !info.IsDir() {
		return nil, err
	}

	d, err := f.Open(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close()

	return d.Readdirnames(-1)
}

// present returns those of names that something is at, a symbolic link counting as itself, sorted.
func (f *FS) present(names []string) ([]string, error) {
	var found []string

	for _, name := range names {
		_, _, err := f.LstatIfPossible(name)
		if err == nil {
			found = append(found, name)
		} else if !f.absent(name, err) {
			return nil, err
		}
	}

	slices.Sort(found)

	return found, nil
}

// TempFile creates a file under a name nothing else has, in the directory dir, or in the disk's root when dir is empty,
// and opens it to read and write. Its mode is 0600, for its owner alone, which renaming it keeps. The name is pattern
// with a random text in place of its last "*", or after it when it has none; a pattern with a slash fails with an error
// matching [fs.ErrInvalid]. The caller removes the file, whose Name the disk takes.
func (f *FS) TempFile(dir, pattern string) (afero.File, error) {
	var file afero.File

	_, err := createTemp(dir, pattern, func(name string) error {
		var err error

		file, err = f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)

		return err
	})
	if err != nil {
		return nil, err
	}

	return file, nil
}

// TempDir creates a directory under a name nothing else has, chosen as [FS.TempFile] chooses one, and returns the name.
// Its mode is 0700, for its owner alone. The caller removes the directory.
func (f *FS) TempDir(dir, pattern string) (string, error) {
	return createTemp(dir, pattern, func(name string) error { return f.Mkdir(name, 0o700) })
}

// createTemp calls create with a new name in dir, and again with another while the name it gave is taken, and returns the
// name that wasn't.
func createTemp(dir, pattern string, create func(name string) error) (string, error) {
	if dir == "" {
		dir = root
	}

	cleaned, ok := clean(dir)

	if !ok {
		return "", &fs.PathError{Op: "createtemp", Path: dir, Err: fs.ErrInvalid}
	}

	if strings.ContainsRune(pattern, '/') {
		return "", &fs.PathError{Op: "createtemp", Path: pattern, Err: fs.ErrInvalid}
	}

	prefix, suffix, _ := strings.CutLast(pattern, "*")

	var err error

	for range tempAttempts {
		name := path.Join(cleaned, prefix+rand.Text()+suffix)

		if err = create(name); err == nil {
			return name, nil
		}

		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}

	return "", err
}

// absent reports whether err, a failure to reach what's at name, means that nothing is there. Systems differ on a name
// under a file: one says that its parent isn't a directory, another only that it failed, and a driver of an app's own may
// pass that on. So any error but not existing has the parents looked at.
func (f *FS) absent(name string, err error) bool {
	return errors.Is(err, fs.ErrNotExist) || f.nowhere(name)
}
