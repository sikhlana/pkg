package fxwiring

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.uber.org/fx"
)

// Factories registers what a module's instances can run on, such as a cache's stores: each under a name, with a
// factory that builds a T from an instance's name and the config section the instance holds under that name. Those of
// [Factories.Unnamed] build it from the section alone. The zero Factories isn't usable; build one with [FactoriesOf].
type Factories[T any] struct {
	w         Wiring
	noun      string
	duplicate error
	unnamed   bool
}

// Factory is one registered factory. A module takes those registered from their group, and [Factories.Index] gives
// them back by name.
type Factory[T any] struct {
	name    string
	section reflect.Type
	factory reflect.Value
	unnamed bool
}

// Section is one field of an app's struct of sections, as [SectionsOf] reads it. A module whose Config holds a section
// itself, such as cache's memory section, gives [Factory.Build] one of its own beside the app's, and never gives it to
// [Factories.Index].
type Section struct {
	// Key is the section's config key in lowercase, which names the factory the section belongs to.
	Key string

	// Field is the field's Go path, such as Shared.Redis, for errors.
	Field string

	// Value is the section itself.
	Value reflect.Value
}

// FactoriesOf returns the [Factories] of w's module, whose errors call what a factory builds noun, such as "store",
// and fail with duplicate, a sentinel of the module's own, for a name registered twice. The module collects what's
// registered as a []Factory[T] from the group group:"<module>:<noun>::registered", such as
// group:"cache:store::registered". FactoriesOf panics on a noun that isn't a valid kind. It's a function, not a method
// on [Wiring], for the reason [Settings] is.
func FactoriesOf[T any](w Wiring, noun string, duplicate error) Factories[T] {
	checkKind("FactoriesOf", noun)

	return Factories[T]{w: w, noun: noun, duplicate: duplicate}
}

// Unnamed returns f for a module an app has one instance of: its factories take a section and no name.
func (f Factories[T]) Unnamed() Factories[T] {
	f.unnamed = true

	return f
}

// Provide registers the factory name. constructor can take anything fx can supply, and returns the factory, optionally
// followed by an error: a func taking an instance's name and its section, of any type, and returning a T, optionally
// followed by an error. Of [Factories.Unnamed], the factory takes the section alone. anns are applied to constructor
// after Provide's own, and are for its inputs; one that tags the result fails startup with fx's error. An invalid name
// fails startup with [ErrInvalidName], and a constructor of any other shape with [ErrInvalidBuild], naming the module,
// the name and the type.
func (f Factories[T]) Provide(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := f.w.CheckName(name); err != nil {
		return fx.Error(err)
	}

	section, err := f.sectionType(name, reflect.TypeOf(constructor))
	if err != nil {
		return fx.Error(err)
	}

	builtTag := fmt.Sprintf(`name:"%s:factory::built"`, f.w.module)

	// The factory's own type is known only here, so it's provided as any, privately, and paired with its name.
	return f.w.Module(
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(any)), fx.ResultTags(builtTag)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(factory any) Factory[T] {
			return Factory[T]{name: name, section: section, factory: reflect.ValueOf(factory), unnamed: f.unnamed}
		}, fx.ParamTags(builtTag), fx.ResultTags(fmt.Sprintf(`group:"%s:%s::registered"`, f.w.module, f.noun)))),
	)
}

// Index returns registered by name, once it has checked sections, the app's, against it. It fails with the module's
// own sentinel for the first name, in sorted order, registered twice; otherwise with [ErrUndeclared] for each section
// whose key names no registered factory, and [ErrInvalidBuild] for each of another type than its factory takes, joined.
// The errors name the section's field. A section of the module's own goes to [Factory.Build] alone: here it would fail
// an app that doesn't register its factory.
func (f Factories[T]) Index(registered []Factory[T], sections []Section) (map[string]Factory[T], error) {
	byName := make(map[string]Factory[T], len(registered))

	for _, r := range slices.SortedFunc(slices.Values(registered), func(a, b Factory[T]) int {
		return strings.Compare(a.name, b.name)
	}) {
		if _, taken := byName[r.name]; taken {
			return nil, fmt.Errorf("%w: %q", f.duplicate, r.name)
		}

		byName[r.name] = r
	}

	var errs []error

	for _, s := range sections {
		r, ok := byName[s.Key]

		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("%w: %s: %s section %s, field %s, names no registered %s; %s",
				ErrUndeclared, f.w.module, f.noun, s.Key, s.Field, f.noun, f.List(byName)))
		case s.Value.Type() != r.section:
			errs = append(errs, fmt.Errorf("%w: %s: %s section %s, field %s, is %v, but %s %s takes %v",
				ErrInvalidBuild, f.w.module, f.noun, s.Key, s.Field, s.Value.Type(), f.noun, r.name, r.section))
		}
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return byName, nil
}

// List describes the names in registered, sorted, for an error: "registered: memory, redis", or "none registered".
func (Factories[T]) List(registered map[string]Factory[T]) string {
	if len(registered) == 0 {
		return "none registered"
	}

	return "registered: " + strings.Join(slices.Sorted(maps.Keys(registered)), ", ")
}

// sectionType returns the type of section the factory that ct, a constructor's type, returns takes, failing with
// [ErrInvalidBuild] for any shape but the one [Factories.Provide] documents.
func (f Factories[T]) sectionType(name string, ct reflect.Type) (reflect.Type, error) {
	want := reflect.TypeFor[T]()

	if isConstructor(ct) {
		ft, _ := result(ct)

		if isBuild(ft) && f.takesInputs(ft) {
			if built, one := result(ft); one && built.AssignableTo(want) {
				return ft.In(ft.NumIn() - 1), nil
			}
		}
	}

	takes := "an instance's name and section"

	if f.unnamed {
		takes = "a section and no name"
	}

	return nil, fmt.Errorf("%w: %s: %s %q: constructor is %v, not a func returning a factory, optionally followed by "+
		"an error, that takes %s and returns a %v, optionally followed by an error",
		ErrInvalidBuild, f.w.module, f.noun, name, ct, takes, want)
}

// takesInputs reports whether ft, a factory's type, takes what f's factories are given: an instance's name and a section,
// or the section alone when f is unnamed.
func (f Factories[T]) takesInputs(ft reflect.Type) bool {
	if f.unnamed {
		return ft.NumIn() == 1
	}

	return ft.NumIn() == 2 && ft.In(0) == reflect.TypeFor[string]()
}

// Build builds the instance name from its own sections, which [Factories.Index] checked the types of: the factory gets
// the one under its name, the last when there are several, or a zero one. One of [Factories.Unnamed] is given no name,
// whatever name is. Build returns the factory's error as it is, for the module to word.
func (f Factory[T]) Build(name string, sections []Section) (T, error) {
	section := reflect.Zero(f.section)

	for _, s := range sections {
		if s.Key == f.name {
			section = s.Value
		}
	}

	args := []reflect.Value{reflect.ValueOf(name), section}

	if f.unnamed {
		args = args[1:]
	}

	out := f.factory.Call(args)

	var built T

	if len(out) == 2 && !out[1].IsNil() {
		err, _ := reflect.TypeAssert[error](out[1]) // The factory's shape was checked when it was registered.

		return built, err
	}

	reflect.ValueOf(&built).Elem().Set(out[0])

	return built, nil
}

// SectionsOf returns the sections v holds, an app's struct with a field per section, or its zero value to check the
// struct's shape: one per field that has a key. keyOf returns a field's config key, empty for a squashed field, whose
// own fields sit at v's level, and false for a field with none; a module passes configvalidator.KeySegment. Keys are
// matched ignoring case, as mapstructure matches them, and a squashed pointer counts as what it points to, or as a zero
// struct when it's nil. SectionsOf panics if v isn't a struct.
func SectionsOf(v any, keyOf func(reflect.StructField) (string, bool)) []Section {
	rv := reflect.ValueOf(v)

	if rv.Kind() != reflect.Struct {
		panic(fmt.Sprintf("fxwiring: SectionsOf: %T is not a struct", v))
	}

	return appendSections(nil, rv, "", keyOf)
}

// appendSections appends to sections those of the struct v, which sits at the Go path prefix.
func appendSections(
	sections []Section,
	v reflect.Value,
	prefix string,
	keyOf func(reflect.StructField) (string, bool),
) []Section {
	for f, fv := range v.Fields() {
		key, ok := keyOf(f)

		if !ok {
			continue
		}

		if key != "" {
			sections = append(sections, Section{Key: strings.ToLower(key), Field: prefix + f.Name, Value: fv})

			continue
		}

		if fv.Kind() == reflect.Pointer {
			fv = pointee(fv)
		}

		if fv.Kind() == reflect.Struct {
			sections = appendSections(sections, fv, prefix+f.Name+".", keyOf)
		}
	}

	return sections
}

// pointee returns what the pointer p points to, or its zero value when p is nil.
func pointee(p reflect.Value) reflect.Value {
	if p.IsNil() {
		return reflect.Zero(p.Type().Elem())
	}

	return p.Elem()
}
