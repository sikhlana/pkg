package plan

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
	"go.saifmahmud.name/pkg/tools/release/internal/mise"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

// Tools returns the binary names of the go: tools mise.toml pins that a pull request must scan, sorted: those whose pin
// the change adds or changes, or all of them when it changes .go-version.
func (c Change) Tools(ctx context.Context, repo git.Repo) ([]string, error) {
	head, _, err := repo.FileAt(ctx, "HEAD", mise.File)
	if err != nil {
		return nil, err
	}

	base, _, err := repo.FileAt(ctx, c.mergeBase, mise.File)
	if err != nil {
		return nil, err
	}

	return BumpedTools(base, head, slices.Contains(c.Files, workspace.GoVersionFile))
}

// BumpedTools compares two mise.toml files, either empty when absent, and returns the binary names, as mise.BinaryName
// returns them, of the go: tools whose pin head adds or changes, or, when goVersionChanged, of every go: tool head
// pins, sorted. A removed pin names nothing, and prebuilt tools are never named: their upstream binaries link whatever
// standard library upstream built them with, which nothing here can fix, so only the weekly scan covers them.
func BumpedTools(base, head []byte, goVersionChanged bool) ([]string, error) {
	basePins, err := mise.Pins(base)
	if err != nil {
		return nil, fmt.Errorf("reading the merge base's pins: %w", err)
	}

	headPins, err := mise.Pins(head)
	if err != nil {
		return nil, fmt.Errorf("reading HEAD's pins: %w", err)
	}

	var names []string

	for key, pin := range headPins {
		if !mise.IsGoBackend(key) {
			continue
		}

		if goVersionChanged || !reflect.DeepEqual(basePins[key], pin) {
			names = append(names, mise.BinaryName(key))
		}
	}

	slices.Sort(names)

	return slices.Compact(names), nil
}
