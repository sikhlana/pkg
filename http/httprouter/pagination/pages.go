package pagination

import (
	"fmt"

	"go.saifmahmud.name/pkg/crypt"
)

// Pages is one endpoint's paging settings: build it once in the handler's constructor and answer each request with one
// of its methods. An offset endpoint, served by [Pages.Offset] or [Pages.Simple], leaves Keyring unset. Each of them
// panics, naming itself, when DefaultSize is below 1 or MaxSize is below DefaultSize, and [Pages.Cursor] when Keyring
// is nil, before resolving the page: each is a wiring mistake, which the router's panic recovery renders as a 500
// problem on the first request.
type Pages struct {
	// Keyring signs and verifies the endpoint's cursors: the app's *crypt.Keyring. Only Cursor reads it.
	Keyring *crypt.Keyring

	// DefaultSize is the page size of a request that sends no per_page.
	DefaultSize int

	// MaxSize is the largest per_page a request may send; a larger one fails as httppagination.ErrPerPageTooLarge.
	MaxSize int
}

// check panics, naming method, the one that called it, when p's page sizes are unusable.
func (p Pages) check(method string) {
	if p.DefaultSize < 1 {
		panic(fmt.Sprintf("pagination: %s: default page size %d below 1", method, p.DefaultSize))
	}

	if p.MaxSize < p.DefaultSize {
		panic(
			fmt.Sprintf(
				"pagination: %s: max page size %d below default page size %d",
				method,
				p.MaxSize,
				p.DefaultSize,
			),
		)
	}
}
