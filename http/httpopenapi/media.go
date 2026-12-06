package httpopenapi

import (
	"reflect"
	"slices"
	"strings"
)

// mediaTypes returns the exact media types the document's codecs claim for a body of type t, each once: those of
// each codec that can decode into t for a request, and of each that writes a content type and can encode t for a
// response. t is offered as a pointer to its element, the form a proto codec needs, whether it was given as a value
// or a pointer. Type ranges such as text/* are left out.
func (d *Document) mediaTypes(t reflect.Type, decode bool) []string {
	v := reflect.New(deref(t)).Interface()

	var types []string

	for _, c := range d.codecs {
		if decode && !c.CanDecode(v) || !decode && (c.ContentType() == "" || !c.CanEncode(v)) {
			continue
		}

		for _, mt := range c.MediaTypes() {
			if !strings.Contains(mt, "*") && !slices.Contains(types, mt) {
				types = append(types, mt)
			}
		}
	}

	return types
}
