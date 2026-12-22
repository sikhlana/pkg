package readme

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Outline names the rules a README is checked against.
type Outline int

// The outlines a directory's place picks.
const (
	// None is a tool's: under tools/, its README is accepted as it is.
	None Outline = iota
	// Library is a library module's: title, overview, Configuration, Exported Members, Usage and Test Helpers.
	Library
	// Command is a released command's, under cmd/: title, overview, Running and Commands.
	Command
)

// Root files and directories a Place is found by.
const (
	// WorkFile marks the repository root.
	WorkFile = "go.work"
	// ModFile marks a module's directory.
	ModFile = "go.mod"
	// File is a module's README.
	File = "README.md"
	// ToolsDir holds repository tooling, which has no outline.
	ToolsDir = "tools"
	// CommandsDir holds released commands.
	CommandsDir = "cmd"
	// TestingDir holds consumer-facing doubles, testing/<package>test.
	TestingDir = "testing"
)

// Place is where a directory sits in the repository, which picks its README's outline.
type Place struct {
	// Root is the repository root: the nearest directory at or above Dir holding go.work.
	Root string
	// Dir is the directory, absolute.
	Dir string
	// Rel is Dir's path from Root, slash-separated.
	Rel string
	// Outline is the outline Dir's README follows.
	Outline Outline
	// Package is the module's package name, its directory's last element.
	Package string
	// TestHelpers reports whether testing/<Package>test holds a module, which the README's Test Helpers section
	// describes.
	TestHelpers bool
}

// Locate returns dir's place: under tools/ it has no outline, under cmd/ the command outline, and anywhere else holding
// a go.mod the library outline. A directory with no go.work at or above it fails with ErrNoRepository, and one that
// is none of those with ErrNoModule.
func Locate(dir string) (Place, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Place{}, fmt.Errorf("resolving %s: %w", dir, err)
	}

	root, err := FindRoot(abs)
	if err != nil {
		return Place{}, err
	}

	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return Place{}, fmt.Errorf("resolving %s from %s: %w", abs, root, err)
	}

	p := Place{Root: root, Dir: abs, Rel: filepath.ToSlash(rel), Package: filepath.Base(abs)}

	hasMod, err := exists(filepath.Join(abs, ModFile))
	if err != nil {
		return Place{}, err
	}

	switch {
	case p.Rel == ToolsDir || strings.HasPrefix(p.Rel, ToolsDir+"/"):
		p.Outline = None
	case strings.HasPrefix(p.Rel, CommandsDir+"/"):
		p.Outline = Command
	case hasMod:
		p.Outline = Library
	default:
		return Place{}, fmt.Errorf("%w: %s has no %s", ErrNoModule, p.Rel, ModFile)
	}

	p.TestHelpers, err = exists(filepath.Join(root, TestingDir, p.Package+"test", ModFile))
	if err != nil {
		return Place{}, err
	}

	return p, nil
}

// TestHelpersDir returns the path of the double module Test Helpers describes, from the repository root.
func (p Place) TestHelpersDir() string {
	return path.Join(TestingDir, p.Package+"test")
}

// FindRoot returns the nearest directory at or above dir holding go.work, or ErrNoRepository.
func FindRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", dir, err)
	}

	for d := abs; ; d = filepath.Dir(d) {
		found, statErr := exists(filepath.Join(d, WorkFile))
		if statErr != nil {
			return "", statErr
		}

		if found {
			return d, nil
		}

		if filepath.Dir(d) == d {
			return "", fmt.Errorf("%w: no %s at or above %s", ErrNoRepository, WorkFile, dir)
		}
	}
}

func exists(p string) (bool, error) {
	_, err := os.Stat(p)

	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}
