package pagination

import (
	"fmt"

	"go.saifmahmud.name/pkg/http/httppagination"
)

// Pages is one endpoint's paging settings: build it once in the handler's constructor and pass it to every call. An
// offset endpoint, served by Offset or Simple, leaves Signer unset. Every helper panics, naming itself, when
// DefaultSize is below 1 or MaxSize is below DefaultSize, and Cursor when Signer is nil, before resolving the page:
// each is a wiring mistake, which the router's panic recovery renders as a 500 problem on the first request.
type Pages struct {
	// Signer signs and verifies the endpoint's cursors: the app's *httppagination.Signer. Only Cursor reads it.
	Signer *httppagination.Signer

	// DefaultSize is the page size of a request that sends no per_page.
	DefaultSize int

	// MaxSize is the largest per_page a request may send; a larger one fails as httppagination.ErrPerPageTooLarge.
	MaxSize int
}

// check panics, naming helper, when p's page sizes are unusable.
func (p Pages) check(helper string) {
	if p.DefaultSize < 1 {
		panic(fmt.Sprintf("pagination: %s: default page size %d below 1", helper, p.DefaultSize))
	}

	if p.MaxSize < p.DefaultSize {
		panic(
			fmt.Sprintf(
				"pagination: %s: max page size %d below default page size %d",
				helper,
				p.MaxSize,
				p.DefaultSize,
			),
		)
	}
}
