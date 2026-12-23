// Command release runs this repository's release CI: plan and check on pull requests, publish on push to main, and
// vulncheck every week.
package main

import (
	"go.saifmahmud.name/pkg/cli"

	"go.saifmahmud.name/pkg/tools/release/cmd"
)

func main() {
	cli.Main(cmd.Root)
}
