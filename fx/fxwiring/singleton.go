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
// [Wiring], because methods can't take type parameters.
func Settings[S any](w Wiring, s S) fx.Option {
	settingsType[S]("Settings", w)

	return fx.Supply(fx.Annotate(s, fx.ResultTags(w.settingsTag())))
}

// AsSettings annotates v, an S or a constructor returning exactly S first, to provide the Settings of w's module. S is
// the module's own Settings type, which a module's AsSettings(v any) names. It panics, naming the module, if S isn't a
// struct named Settings, or if v is of any other type, such as another package's Settings or a constructor returning a
// pointer to S, since the build would never see what it provides.
//
// An S goes in [fx.Supply], as [Settings] does, and a constructor goes in [fx.Provide]. A constructor passed to
// fx.Supply supplies the func itself, and the build's Settings stay zero with no error, since fx can't tell an unused
// value under the tag from one never given.
func AsSettings[S any](w Wiring, v any) any {
	want := settingsType[S]("AsSettings", w)
	t := reflect.TypeOf(v)

	if t != nil && t.Kind() == reflect.Func && t.NumOut() > 0 {
		t = t.Out(0)
	}

	if t != want {
		panic(fmt.Sprintf("fxwiring: AsSettings: wiring %s: %v is neither %v nor a constructor returning it first",
			w.module, reflect.TypeOf(v), want))
	}

	return fx.Annotate(v, fx.ResultTags(w.settingsTag()))
}

// settingsType returns S, panicking as fn, naming w's module, unless it's a struct named Settings.
func settingsType[S any](fn string, w Wiring) reflect.Type {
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

// singletonBuild returns the constructor fx provides for the module: build, taking its Settings optionally under the
// settings tag and its other inputs through one [fx.In] struct.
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

	return adapt(reflect.ValueOf(build), nil, tags, params), nil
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
