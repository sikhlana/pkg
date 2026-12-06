package httpopenapi

import (
	"cmp"
	"reflect"
	"slices"
)

// flatField is a field of a struct, an embedded struct's fields counting as the struct's own, with what decides
// which of several fields under one name a decoder fills: how deep it's embedded, and whether a tag names it.
type flatField struct {
	field  reflect.StructField
	index  []int
	tagged bool
	key    string
}

// dominant returns fields without those another field under the same key hides, in their order, by encoding/json's
// rule, which Echo's binder follows too: of the fields under one key, only the shallowest count, and of several
// equally shallow ones, the one a tag names wins, or none does when that doesn't settle it.
func dominant(fields []flatField) []flatField {
	byKey := map[string][]flatField{}

	for _, f := range fields {
		byKey[f.key] = append(byKey[f.key], f)
	}

	winners := map[string]flatField{}

	for key, group := range byKey {
		depth := slices.MinFunc(group, func(a, b flatField) int { return cmp.Compare(len(a.index), len(b.index)) })
		group = slices.DeleteFunc(group, func(f flatField) bool { return len(f.index) > len(depth.index) })

		if len(group) > 1 {
			group = slices.DeleteFunc(group, func(f flatField) bool { return !f.tagged })
		}

		if len(group) == 1 {
			winners[key] = group[0]
		}
	}

	return slices.DeleteFunc(slices.Clone(fields), func(f flatField) bool {
		w, ok := winners[f.key]

		return !ok || !slices.Equal(w.index, f.index)
	})
}

// allJSONFields returns struct t's fields in the order openapi3gen walks them, keyed by the name encoding/json gives
// them: exported, an embedded struct without a json name counting as t's own fields, and leaving out json:"-", funcs
// and channels. Fields hidden under another's name are included; dominant removes them.
func allJSONFields(t reflect.Type) []flatField {
	return walkJSON(t, nil, map[reflect.Type]bool{})
}

// walkJSON walks t for allJSONFields, its fields' indexes starting with prefix. embedding holds the structs embedded
// on the way here, so an embedding cycle ends.
func walkJSON(t reflect.Type, prefix []int, embedding map[reflect.Type]bool) []flatField {
	if embedding[t] {
		return nil
	}

	embedding[t] = true
	defer delete(embedding, t)

	var fields []flatField

	for f := range t.Fields() {
		index := append(slices.Clone(prefix), f.Index...)

		if f.Tag.Get("json") == "-" {
			continue
		}

		if f.Anonymous && tagName(f, "json") == "" {
			if e := deref(f.Type); e.Kind() == reflect.Struct {
				fields = append(fields, walkJSON(e, index, embedding)...)
			}

			continue
		}

		if f.IsExported() && describable(f.Type) {
			fields = append(
				fields,
				flatField{field: f, index: index, tagged: tagName(f, "json") != "", key: jsonName(f)},
			)
		}
	}

	return fields
}

// jsonFields returns struct t's fields as encoding/json takes them: allJSONFields without the fields others hide.
func jsonFields(t reflect.Type) []reflect.StructField {
	var fields []reflect.StructField

	for _, f := range dominant(allJSONFields(t)) {
		fields = append(fields, f.field)
	}

	return fields
}
