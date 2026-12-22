package docs

import (
	"fmt"
	"io"
	"strings"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
)

// List writes every module of index with its module path and its README's overview, from the index alone, so it
// needs no network.
func List(w io.Writer, index []baked.Module) error {
	var b strings.Builder

	for _, m := range index {
		fmt.Fprintf(&b, "%s  %s\n    %s\n\n", m.Package, m.Path, m.Overview)
	}

	b.WriteString(
		"pkg docs <module> [topic] prints a module's Usage, or one topic under it, at the version the current " +
			"project uses; --section prints its Configuration, Exported Members or Test Helpers. pkg docs layout prints " +
			"the layout of a pkg new scaffold.\n",
	)

	return write(w, b.String())
}
