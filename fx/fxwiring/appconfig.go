package fxwiring

import (
	"fmt"
	"path"
	"reflect"

	"go.uber.org/fx"
)

// ProvideConfig gives the module the app's config, which constructor returns: a func taking anything fx can supply and
// returning the module's Config, optionally followed by an error. C is an interface of the module's own, which its
// Config implements whatever the app's sections are, through an unexported method, so that no type of an app's declares
// it. The module collects the config as a C, an optional input, from the name name:"<module>:config::provided". sections
// returns the type of the sections of the Config a C holds; a module passes a method expression on C.
//
// constructor must return the Config itself. Any other type fails startup with [ErrInvalidBuild], naming the module and
// the type: a pointer to a Config, and a struct that embeds one, whose own fields beside it would go unread, included. So
// do sections that aren't a struct. A constructor whose inputs nothing provides fails startup with fx's error, whether or
// not anything uses the module. anns are applied to constructor after ProvideConfig's own, and are for its inputs; one
// that tags the result fails startup with fx's error.
func (w Wiring) ProvideConfig[C any](
	constructor any,
	sections func(C) reflect.Type,
	anns ...fx.Annotation,
) fx.Option {
	ct := reflect.TypeOf(constructor)

	if !returnsConfig(ct, reflect.TypeFor[C]()) {
		return fx.Error(fmt.Errorf("%w: %s: config constructor is %v, not a func returning a %s.Config itself, "+
			"optionally followed by an error", ErrInvalidBuild, w.module, ct, path.Base(w.module)))
	}

	zero, _ := reflect.TypeAssert[C](reflect.Zero(ct.Out(0))) // ct.Out(0) implements C, as checked above.

	if st := sections(zero); st.Kind() != reflect.Struct {
		return fx.Error(fmt.Errorf("%w: %s: config constructor returns %v, whose sections %v aren't a struct",
			ErrInvalidBuild, w.module, ct.Out(0), st))
	}

	tag := fmt.Sprintf(`name:"%s:config::provided"`, w.module)

	return fx.Options(
		fx.Provide(fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(C)), fx.ResultTags(tag)}, anns...)...,
		)),
		// The module takes the config as an optional input, and fx takes one whose constructor can't be called, for want
		// of its own inputs, as one that was never given. Asking for it here fails startup instead.
		fx.Invoke(fx.Annotate(func(C) {}, fx.ParamTags(tag))),
	)
}

// returnsConfig reports whether ct, a constructor's type, returns a module's own config, optionally followed by an error:
// a type that implements source, the module's interface, with methods it declares itself.
func returnsConfig(ct, source reflect.Type) bool {
	if !isConstructor(ct) {
		return false
	}

	out, one := result(ct)

	return one && out.Implements(source) && !borrows(out, source)
}

// borrows reports whether t, which implements source, has its methods from another type: one it points to, holds as an
// interface or embeds. A module's own config declares them itself.
func borrows(t, source reflect.Type) bool {
	switch t.Kind() { //nolint:exhaustive // A type of any other kind declares its own methods.
	case reflect.Pointer, reflect.Interface:
		return true
	case reflect.Struct:
		for f := range t.Fields() {
			if f.Anonymous && f.Type.Implements(source) {
				return true
			}
		}
	}

	return false
}
