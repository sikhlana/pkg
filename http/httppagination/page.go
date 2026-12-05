// Adapted from Laravel Go's pagination package, go.laravel.com v0.2.0 (commit 1e08ef38b3d1), under its MIT licence:
//
// Copyright (c) Laravel Holdings Inc.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated
// documentation files (the "Software"), to deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to
// permit persons to whom the Software is furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all copies or substantial portions of
// the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE
// WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
// OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package httppagination

import "math"

// maxPage is the highest page a request may ask for: 4294967295, or the largest int where that's smaller. It keeps
// every page's offset within what a database takes, for any page size under two billion.
const maxPage = min(math.MaxUint32, math.MaxInt)

// Page is one offset page, as OffsetQuery.Resolve returns it: which page to read and how many items it holds. Bind
// its Limit or FetchSize and its Offset into the page's query.
type Page struct {
	// Number is the 1-based page number.
	Number int

	// Size is the most items the page holds.
	Size int
}

// Offset returns the number of rows before the page. A Number below 1 counts as 1 and one above 4294967295 (or the
// largest int, where that's smaller) as that ceiling, so a Page built by hand still gives a usable offset; an offset
// past the largest int is the largest int.
func (p Page) Offset() int {
	before, size := min(max(p.Number, 1), maxPage)-1, max(p.Size, 1)

	if before > math.MaxInt/size {
		return math.MaxInt
	}

	return before * size
}

// Limit returns the rows to read for a page with a total: Size.
func (p Page) Limit() int {
	return p.Size
}

// FetchSize returns the rows to read for a simple page: Size plus one, the extra row telling whether another page
// follows.
func (p Page) FetchSize() int {
	return p.Size + 1
}
