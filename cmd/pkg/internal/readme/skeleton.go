package readme

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
)

// Write writes the skeleton of p's outline to p's README, refusing with ErrExists to replace one that's there.
func (p Place) Write() (string, error) {
	skeleton, err := p.Skeleton()
	if err != nil {
		return "", err
	}

	path := filepath.Join(p.Dir, File)

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // A README is world-readable.

	if errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("%w: %s", ErrExists, path)
	}

	if err != nil {
		return "", fmt.Errorf("creating %s: %w", path, err)
	}

	if _, err = f.Write(skeleton); err != nil {
		_ = f.Close()

		return "", fmt.Errorf("writing %s: %w", path, err)
	}

	if err = f.Close(); err != nil {
		return "", fmt.Errorf("writing %s: %w", path, err)
	}

	return path, nil
}

// Skeleton returns the README skeleton of p's outline, titled with p's path from the repository root, which
// [Document.Lint] accepts as written: every section the outline requires, Test Helpers exactly when p has a double
// module, and TODO text to replace. A command's skeleton reads its module path from its go.mod.
func (p Place) Skeleton() ([]byte, error) {
	switch p.Outline {
	case Library:
		return []byte(p.librarySkeleton()), nil
	case Command:
		data, err := os.ReadFile(filepath.Join(p.Dir, ModFile))
		if err != nil {
			return nil, fmt.Errorf("reading %s's module path: %w", p.Rel, err)
		}

		return []byte(p.commandSkeleton(modfile.ModulePath(data))), nil
	case None:
		return nil, fmt.Errorf("%w: %s is repository tooling", ErrNoOutline, p.Rel)
	default:
		return nil, fmt.Errorf("%w: %s", ErrNoOutline, p.Rel)
	}
}

func (p Place) librarySkeleton() string {
	var b strings.Builder

	fmt.Fprintf(&b, "# %s\n\nTODO: what %s does, in one or two sentences.\n\n", p.Rel, p.Package)
	fmt.Fprintf(&b, "## %s\n\n", Configuration)
	b.WriteString("TODO: the operator config, or None and why.\n\n")
	b.WriteString("| Field | Type | Description |\n|-------|------|-------------|\n| TODO | TODO | TODO |\n\n")
	fmt.Fprintf(&b, "## %s\n\n", ExportedMembers)
	b.WriteString("| Name | Description |\n|------|-------------|\n| TODO | TODO |\n\n")
	fmt.Fprintf(&b, "## %s\n\n### %s\n\nTODO: using it without fx.\n\n", Usage, Standalone)
	fmt.Fprintf(&b, "### %s\n\nTODO: wiring it into an fx app.\n", WithFx)

	if p.TestHelpers {
		fmt.Fprintf(&b, "\n## %s\n\nTODO: the doubles %s provides.\n", TestHelpers, p.TestHelpersDir())
	}

	return b.String()
}

func (p Place) commandSkeleton(modulePath string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# %s\n\nTODO: what %s does, in one or two sentences.\n\n", p.Rel, p.Package)
	fmt.Fprintf(&b, "## %s\n\n```bash\n", Running)
	fmt.Fprintf(&b, "go run %s@latest --help\ngo install %s@latest\n```\n\n", modulePath, modulePath)
	fmt.Fprintf(&b, "## %s\n\n### TODO\n\nTODO: what the subcommand does.\n", Commands)

	return b.String()
}
