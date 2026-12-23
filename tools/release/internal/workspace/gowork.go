package workspace

import (
	"bytes"
	"errors"
	"fmt"
	goversion "go/version"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

// GoWork returns the go.work the repository rooted at root should have: a go directive, then one use block listing
// every directory outside [ToolsDir] with a go.mod, sorted. The go directive is the highest of [GoVersionFile]'s Go
// version and the listed modules' go directives at that language version, since a module may need a patch release a
// dependency forces and the go command refuses a go.work whose go line is below a module's; a directive at another
// language version is ignored, as the invariants report it. It reads each listed go.mod's go line but never go.work, so
// a go.work that doesn't parse can still be regenerated.
func GoWork(root string) ([]byte, error) {
	goVersion, err := readGoVersion(root)
	if err != nil {
		return nil, err
	}

	dirs, err := findGoModDirs(root)
	if err != nil {
		return nil, err
	}

	for _, dir := range dirs {
		var v string

		if v, err = moduleGoVersion(root, dir); err != nil {
			return nil, err
		}

		if sameLanguage(v, goVersion) && goversion.Compare("go"+v, "go"+goVersion) > 0 {
			goVersion = v
		}
	}

	var b bytes.Buffer

	_, _ = fmt.Fprintf(&b, "go %s\n\nuse (\n", goVersion)

	for _, dir := range dirs {
		_, _ = fmt.Fprintf(&b, "\t./%s\n", dir)
	}

	b.WriteString(")\n")

	return b.Bytes(), nil
}

// moduleGoVersion returns the go directive of dir's go.mod, or "" when it has none.
func moduleGoVersion(root, dir string) (string, error) {
	file := path.Join(dir, GoModFile)

	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", file, err)
	}

	mod, err := modfile.ParseLax(file, data, nil)
	if err != nil {
		return "", fmt.Errorf("parsing %s: %w", file, err)
	}

	if mod.Go == nil {
		return "", nil
	}

	return mod.Go.Version, nil
}

// WriteGoWork writes [GoWork]'s output to root's go.work when the file's bytes differ, and reports whether it wrote.
// It owns the whole file: any other directive, such as toolchain, godebug or replace, is dropped.
func WriteGoWork(root string) (bool, error) {
	want, err := GoWork(root)
	if err != nil {
		return false, err
	}

	p := filepath.Join(root, GoWorkFile)

	have, err := os.ReadFile(p)

	switch {
	case err == nil && bytes.Equal(have, want):
		return false, nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false, fmt.Errorf("reading %s: %w", GoWorkFile, err)
	}

	//nolint:gosec // A committed file, readable by everyone; an existing go.work keeps its mode.
	if err = os.WriteFile(p, want, 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", GoWorkFile, err)
	}

	return true, nil
}
