package httppagination

// The query parameters the request structs bind from.
const (
	paramPage    = "page"
	paramPerPage = "per_page"
	paramCursor  = "cursor"
)

// OffsetQuery is an offset request's page number and page size, bound from the page and per_page query parameters.
// Embed it in a handler's request struct beside its filters, bind and validate that struct, then call Resolve with
// the endpoint's default and cap. An absent value stays nil and takes its default; a value sent, 0 included, fails
// validation when it's below 1, as does a page above 4294967295.
type OffsetQuery struct {
	// Page is the 1-based page number, nil when the request didn't send one.
	Page *int `query:"page" validate:"omitnil,gte=1,lte=4294967295"`

	// PerPage is the page size, nil when the request didn't send one.
	PerPage *int `query:"per_page" validate:"omitnil,gte=1"`
}

// Resolve returns the page to read: page 1 when the request sent no page, and defaultSize items when it sent no page
// size. A page size above maxSize fails with an error matching ErrPerPageTooLarge, rather than being clamped. Call it
// after validating, which rejects values below 1.
func (q OffsetQuery) Resolve(defaultSize, maxSize int) (Page, error) {
	size, err := resolveSize(q.PerPage, defaultSize, maxSize)
	if err != nil {
		return Page{}, err
	}

	number := 1

	if q.Page != nil {
		number = *q.Page
	}

	return Page{Number: number, Size: size}, nil
}

// resolveSize returns the page size a request sent, or defaultSize when it sent none, failing for one above maxSize.
func resolveSize(perPage *int, defaultSize, maxSize int) (int, error) {
	if perPage == nil {
		return defaultSize, nil
	}

	if *perPage > maxSize {
		return 0, &perPageError{limit: maxSize}
	}

	return *perPage, nil
}
