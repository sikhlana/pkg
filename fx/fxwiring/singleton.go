package fxwiring

import (
	"fmt"
	"reflect"
	"slices"

	"go.uber.org/fx"
)

// Singleton returns a singleton module's Module: an [fx.Module] under the module's name, providing what build returns
// and holding opts. build takes any inputs the graph provides untagged, such as the module's Config, then the module's
// Settings, then optionally one struct embedding [fx.In] for its other dependencies, and returns the module's value,
// optionally followed by an error, so New(s Settings) and New(cfg Config, s Settings, p Params) both fit.
//
// build receives the Settings [Settings] or [AsSettings] supplied, or the zero Settings when nothing supplied them.
// The parameter taken as the Settings must be a struct type named Settings: a build of any other shape, nil or variadic
// included, fails startup with [ErrInvalidBuild], naming the module, so a Config can't be taken for optional Settings
// and arrive as its zero value.
func (w Wiring) Singleton(build any, opts ...fx.Option) fx.Option {
	built, err := w.singletonBuild(build)
	if err != nil {
		return fx.Error(err)
	}

	return w.Module(append([]fx.Option{fx.Provide(built)}, opts...)...)
}

// Settings supplies s as the Settings of w's module, for [Wiring.Singleton]'s build. S is the module's own Settings
// type, so a module's WithSettings(s Settings) passes its s straight on. Supplying them twice fails startup with fx's
// error. Settings panics, naming the module, if S isn't a struct named Settings. It's a function, not a method on
// [Wiring], because released modules call it, and one app builds them all against a single fxwiring.
func Settings[S any](w Wiring, s S) fx.Option {
	w.settingsType[S]("Settings")

	return fx.Supply(fx.Annotate(s, fx.ResultTags(w.settingsTag())))
}

// AsSettings annotates v, an S or a constructor returning exactly S first, to provide the Settings of w's module. S is
// the module's own Settings type, which a module's AsSettings(v any) names. It panics, naming the module, if S isn't a
// struct named Settings, or if v is of any other type, such as another package's Settings or a constructor returning a
// pointer to S, since the build would never see what it provides.
//
// An S goes in [fx.Supply], as [Settings] does, and a constructor goes in [fx.Provide]. A constructor whose dependencies
// aren't all provided fails startup once something uses the module. A constructor passed to fx.Supply supplies the func
// itself, and the build's Settings stay zero with no error, since fx can't tell an unused value under the tag from one
// never given. AsSettings is a function for the reason [Settings] is.
func AsSettings[S any](w Wiring, v any) any {
	want := w.settingsType[S]("AsSettings")
	t := reflect.TypeOf(v)

	if t != nil && t.Kind() == reflect.Func && t.NumOut() > 0 {
		t = t.Out(0)
	}

	if t != want {
		panic(fmt.Sprintf("fxwiring: AsSettings: wiring %s: %v is neither %v nor a constructor returning it first",
			w.module, reflect.TypeOf(v), want))
	}

	if fn := reflect.ValueOf(v); isConstructor(fn.Type()) {
		return w.settingsConstructor(fn)
	}

	return fx.Annotate(v, fx.ResultTags(w.settingsTag()))
}

// settingsConstructor returns a constructor fx can provide in place of fn, which returns the module's Settings first.
// It provides them twice: under the settings tag, where a second one fails startup whether or not anything uses the
// module, and in the settings group, for [Wiring.singletonBuild] to find out that fn can't be called.
func (w Wiring) settingsConstructor(fn reflect.Value) any {
	ft := fn.Type()
	outs := slices.Collect(ft.Outs())

	provided := reflect.StructOf([]reflect.StructField{
		{Name: "Out", Type: reflect.TypeFor[fx.Out](), Anonymous: true},
		{Name: "Tagged", Type: outs[0], Tag: reflect.StructTag(w.settingsTag())},
		{Name: "Grouped", Type: outs[0], Tag: reflect.StructTag(w.settingsGroup())},
	})
	outs[0] = provided

	call := fn.Call

	if ft.IsVariadic() {
		call = fn.CallSlice
	}

	return reflect.MakeFunc(reflect.FuncOf(slices.Collect(ft.Ins()), outs, ft.IsVariadic()),
		func(args []reflect.Value) []reflect.Value {
			results := call(args)
			both := reflect.New(provided).Elem()

			both.FieldByName("Tagged").Set(results[0])
			both.FieldByName("Grouped").Set(results[0])

			results[0] = both

			return results
		}).Interface()
}

// settingsType returns S, panicking as fn, naming w's module, unless it's a struct named Settings.
func (w Wiring) settingsType[S any](fn string) reflect.Type {
	t := reflect.TypeFor[S]()

	if !isSettings(t) {
		panic(fmt.Sprintf("fxwiring: %s: wiring %s: %v is not a struct named Settings", fn, w.module, t))
	}

	return t
}

// settingsTag names the module's Settings in the graph.
func (w Wiring) settingsTag() string {
	return fmt.Sprintf(`name:"%s:settings::supplied"`, w.module)
}

// settingsGroup is the group a constructor's Settings join beside their name.
func (w Wiring) settingsGroup() string {
	return fmt.Sprintf(`group:"%s:settings::constructed"`, w.module)
}

// singletonBuild returns the constructor fx provides for the module: build, taking its Settings optionally under the
// settings tag and its other inputs through one [fx.In] struct. The struct also takes the settings group, which build
// never sees: dig gives an optional input its zero value when its constructor's own dependencies are missing, as if
// nothing provided it, but fails for a group's.
func (w Wiring) singletonBuild(build any) (any, error) {
	bt := reflect.TypeOf(build)

	if !isBuild(bt) {
		return nil, w.singletonShapeError(bt)
	}

	inputs, params := split(bt)

	if _, one := result(bt); !one || len(inputs) == 0 || !isSettings(inputs[len(inputs)-1]) ||
		slices.ContainsFunc(inputs, isIn) {
		return nil, w.singletonShapeError(bt)
	}

	tags := make([]string, len(inputs))
	tags[len(tags)-1] = w.settingsTag() + ` optional:"true"`

	return adapt(reflect.ValueOf(build), nil, tags, params, reflect.StructField{
		Name: "Constructed",
		Type: reflect.SliceOf(inputs[len(inputs)-1]),
		Tag:  reflect.StructTag(w.settingsGroup()),
	}), nil
}

// singletonShapeError reports, as [ErrInvalidBuild], a build of type bt that doesn't take what [Wiring.Singleton]
// passes it.
func (w Wiring) singletonShapeError(bt reflect.Type) error {
	return fmt.Errorf("%w: %s: build is %v, not a func taking its graph inputs, then a struct named Settings, then "+
		"optionally an fx.In struct, and returning one value, optionally followed by an error", ErrInvalidBuild,
		w.module, bt)
}

// isSettings reports whether t is a struct type named Settings.
func isSettings(t reflect.Type) bool {
	return t != nil && t.Kind() == reflect.Struct && t.Name() == "Settings"
}
