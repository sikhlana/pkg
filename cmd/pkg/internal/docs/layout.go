package docs

import (
	_ "embed"
	"io"
)

//go:embed layout.md
var layout string

// LayoutTopic is the name pkg docs takes for the scaffold's layout; no module's package has it.
const LayoutTopic = "layout"

// Layout writes the layout of a scaffold pkg new writes: its shape, its tree, and the recipes that belong to no module,
// for a domain module, a handler, a server, a command, request ids, a command-line tool's operator config and a new
// lint ban.
func Layout(w io.Writer) error {
	return write(w, layout)
}
