// Package protoenum projects a generated protobuf enum into the full proto value names its
// consumers exchange, such as an OpenAPI enum, a structured-output vocabulary or a list filter, and
// resolves those names back to enum values.
package protoenum

import (
	"slices"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// Enum is the constraint a generated protobuf enum type satisfies.
type Enum interface {
	~int32
	Descriptor() protoreflect.EnumDescriptor
}

// Vocabulary is the projection of one enum: the names of its admitted values, in enum order, and
// the lookup from each name back to its value. It never changes once built, so it's safe to share
// and to read from several goroutines at once.
type Vocabulary[E Enum] struct {
	names  []string
	byName map[string]E
}

// Project builds the Vocabulary of E, listing each admitted value by its full proto value name in
// declaration order. Without options the zero value is withheld; an option replaces that rule, and
// when several are given the last one decides.
func Project[E Enum](opts ...Option[E]) Vocabulary[E] {
	admit := func(value E) bool { return value != 0 }

	for _, opt := range opts {
		admit = opt(admit)
	}

	var zero E

	values := zero.Descriptor().Values()
	vocabulary := Vocabulary[E]{
		names:  make([]string, 0, values.Len()),
		byName: make(map[string]E, values.Len()),
	}

	for i := range values.Len() {
		descriptor := values.Get(i)
		value := E(descriptor.Number())

		if !admit(value) {
			continue
		}

		name := string(descriptor.Name())
		vocabulary.names = append(vocabulary.names, name)
		vocabulary.byName[name] = value
	}

	return vocabulary
}

// Names returns every value name of an enum descriptor in declaration order, the zero value's
// included, for a caller that has the descriptor but not the enum's Go type.
func Names(descriptor protoreflect.EnumDescriptor) []string {
	values := descriptor.Values()
	names := make([]string, 0, values.Len())

	for i := range values.Len() {
		names = append(names, string(values.Get(i).Name()))
	}

	return names
}

// Values returns the admitted value names in enum order. The slice is a copy, so changing it
// leaves the Vocabulary as it was.
func (v Vocabulary[E]) Values() []string {
	return slices.Clone(v.names)
}

// Lookup returns the value a name resolves to and true. The name must match an admitted value's
// name exactly; a withheld value's name, an unknown name or one differing only in case returns the
// zero value and false.
func (v Vocabulary[E]) Lookup(name string) (E, bool) {
	value, ok := v.byName[name]

	return value, ok
}
