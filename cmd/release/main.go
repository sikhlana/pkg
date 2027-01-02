// Command release runs the release CI of a repository of Go modules laid out like this one: plan and check on pull
// requests, publish on push to the default branch, and vulncheck every week.
package main

import (
	"go.saifmahmud.name/pkg/cli"

	"go.saifmahmud.name/pkg/cmd/release/internal/cmd"
)

func main() {
	cli.Main(cmd.Root)
}
