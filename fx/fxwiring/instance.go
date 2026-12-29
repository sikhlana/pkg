package fxwiring

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"go.uber.org/fx"
)

// instanceKind is the kind an instance's name is declared under unless [Kind] gives another.
const instanceKind = "instance"

// InstanceOption sets how [Wiring.Instance] wires one instance.
type InstanceOption func(*instanceOptions)

// instanceOptions holds what an instance's InstanceOptions set.
type instanceOptions struct {
	specAnns   []fx.Annotation
	paramTags  []string
	resultTags []string
	as         [][]any
	kind       string
}

// SpecAnnotations annotates the spec constructor with anns, after fxwiring's own result tag and any earlier
// SpecAnnotations: they're for its inputs and hooks ([fx.ParamTags], [fx.From], [fx.OnStart], [fx.OnStop]). One that
// tags or converts its result fails startup with fx's error.
func SpecAnnotations(anns ...fx.Annotation) InstanceOption {
	return func(o *instanceOptions) {
		o.specAnns = append(o.specAnns, anns...)
	}
}

// ParamTags tags build's inputs between the spec and its Params struct, one tag per input in order, as [fx.ParamTags]
// does; "" leaves one untagged. A later ParamTags tags the inputs after an earlier one's.
func ParamTags(tags ...string) InstanceOption {
	return func(o *instanceOptions) {
		o.paramTags = append(o.paramTags, tags...)
	}
}

// ResultTags tags build's results, as [fx.ResultTags] does. A later ResultTags tags the results after an earlier one's.
func ResultTags(tags ...string) InstanceOption {
	return func(o *instanceOptions) {
		o.resultTags = append(o.resultTags, tags...)
	}
}

// As provides build's results as the given interfaces, as [fx.As] does. Each As adds its own [fx.As], so the results
// are provided as every interface given.
func As(interfaces ...any) InstanceOption {
	return func(o *instanceOptions) {
		o.as = append(o.as, interfaces)
	}
}

// Kind declares the instance's name under kind instead of "instance", for a module whose instances are, say, queues.
// [Wiring.Instance] panics if kind isn't a valid name.
func Kind(kind string) InstanceOption {
	return func(o *instanceOptions) {
		o.kind = kind
	}
}

// Instance wires the module's instance name. spec is a constructor taking anything fx can supply and returning the
// instance's spec, optionally followed by an error; it's provided only to this instance's build, so no other instance
// or constructor can inject it. build takes the name, then the spec, then one input per [ParamTags] tag, then
// optionally one struct embedding [fx.In] for its other dependencies, and returns the instance, optionally followed by
// an error. What build returns is provided as [ResultTags] and [As] say, or untagged.
//
// The name joins the module's declared set of kind instance, or the kind [Kind] gives. An invalid name fails startup
// with [ErrInvalidName]. Wiring the same name twice in the module fails startup, whatever the kinds and whatever the
// results are provided as. A build of any other shape, nil or variadic included, or a spec that doesn't return exactly
// the spec build takes, such as a pointer to it, fails startup with [ErrInvalidBuild], naming the module, the instance
// and the types. Instance panics on an invalid kind.
func (w Wiring) Instance(name string, spec, build any, opts ...InstanceOption) fx.Option {
	o := instanceOptions{kind: instanceKind}

	for _, opt := range opts {
		opt(&o)
	}

	checkKind("Instance", o.kind)

	if err := w.CheckName(name); err != nil {
		return fx.Error(err)
	}

	specTag := w.specTag(name)

	built, err := w.instanceBuild(name, spec, build, specTag, o)
	if err != nil {
		return fx.Error(err)
	}

	// The marker comes first, so a repeated name fails on it before anything else the two instances share. It leaves
	// the kind out, so a name can't be wired twice under two kinds either.
	return fx.Module(w.module,
		fx.Supply(fx.Annotate(name, fx.ResultTags(fmt.Sprintf(`name:"%s:instance::wired:%s"`, w.module, name)))),
		fx.Provide(fx.Private, fx.Annotate(spec, append([]fx.Annotation{fx.ResultTags(specTag)}, o.specAnns...)...)),
		fx.Provide(built),
		w.declare(o.kind, name),
	)
}

// specTag names the instance name's spec inside its own [fx.Module], where it's provided privately.
func (w Wiring) specTag(name string) string {
	return fmt.Sprintf(`name:"%s:spec::provided:%s"`, w.module, name)
}

// instanceBuild returns the constructor fx provides for the instance name: build, taking the spec under specTag and
// its other inputs through one [fx.In] struct, with its results annotated as o says. It checks spec returns the spec
// build takes, since fx would otherwise report it missing under a tag the caller never wrote.
func (w Wiring) instanceBuild(name string, spec, build any, specTag string, o instanceOptions) (any, error) {
	bt := reflect.TypeOf(build)

	if !isBuild(bt) {
		return nil, w.instanceShapeError(name, bt, len(o.paramTags))
	}

	inputs, params := split(bt)

	if _, one := result(bt); !one || len(inputs) != 2+len(o.paramTags) || inputs[0] != reflect.TypeFor[string]() ||
		slices.ContainsFunc(inputs, isIn) {
		return nil, w.instanceShapeError(name, bt, len(o.paramTags))
	}

	if st := reflect.TypeOf(spec); !returns(st, inputs[1]) {
		return nil, fmt.Errorf("%w: %s: instance %q: spec is %v, not a constructor returning %v, optionally followed "+
			"by an error", ErrInvalidBuild, w.module, name, st, inputs[1])
	}

	fn := adapt(
		reflect.ValueOf(build),
		[]reflect.Value{reflect.ValueOf(name)},
		append([]string{specTag}, o.paramTags...),
		params,
	)

	var anns []fx.Annotation

	if len(o.resultTags) > 0 {
		anns = append(anns, fx.ResultTags(o.resultTags...))
	}

	for _, interfaces := range o.as {
		anns = append(anns, fx.As(interfaces...))
	}

	return fx.Annotate(fn, anns...), nil
}

// instanceShapeError reports, as [ErrInvalidBuild], a build of type bt that doesn't take what [Wiring.Instance] passes
// it.
func (w Wiring) instanceShapeError(name string, bt reflect.Type, tagged int) error {
	return fmt.Errorf("%w: %s: instance %q: build is %v, not a func taking the name, the spec, one input per "+
		"ParamTags tag (%d) and optionally an fx.In struct, and returning one value, optionally followed by an error",
		ErrInvalidBuild, w.module, name, bt, tagged)
}

// isConstructor reports whether t is a func, which fx can provide.
func isConstructor(t reflect.Type) bool {
	return t != nil && t.Kind() == reflect.Func
}

// isBuild reports whether t is a func that fxwiring can call with the inputs it gathers, one value per parameter, so
// not a variadic one.
func isBuild(t reflect.Type) bool {
	return isConstructor(t) && !t.IsVariadic()
}

// result returns the value the func type t returns, when it returns exactly one, optionally followed by an error.
func result(t reflect.Type) (reflect.Type, bool) {
	errorType := reflect.TypeFor[error]()

	switch {
	case t.NumOut() == 1 && t.Out(0) != errorType:
		return t.Out(0), true
	case t.NumOut() == 2 && t.Out(0) != errorType && t.Out(1) == errorType:
		return t.Out(0), true
	default:
		return nil, false
	}
}

// returns reports whether t is a constructor returning exactly want, optionally followed by an error.
func returns(t, want reflect.Type) bool {
	if !isConstructor(t) {
		return false
	}

	got, one := result(t)

	return one && got == want
}

// split returns bt's parameters before its trailing [fx.In] struct, and whether it has one.
func split(bt reflect.Type) ([]reflect.Type, bool) {
	inputs := slices.Collect(bt.Ins())

	if n := len(inputs); n > 0 && isIn(inputs[n-1]) {
		return inputs[:n-1], true
	}

	return inputs, false
}

// isIn reports whether t is [fx.In] or a struct embedding it, directly or through another embedded struct, as dig
// tells a parameter object apart.
func isIn(t reflect.Type) bool {
	if t == reflect.TypeFor[fx.In]() {
		return true
	}

	if t.Kind() != reflect.Struct {
		return false
	}

	for f := range t.Fields() {
		if f.Anonymous && isIn(f.Type) {
			return true
		}
	}

	return false
}

// adapt returns a constructor fx can provide in place of build, which fx won't let take [fx.ParamTags] beside an
// [fx.In] struct. It takes one struct embedding fx.In, with a field per tag, under that tag, for build's parameters
// after leading, and build's trailing fx.In struct as a nested, untagged field when params is set; it calls build with
// leading, then those fields in order, and returns what build returns. The struct ends with the fields in required, which
// fx fills too, so what they need must be there, but which build doesn't get.
func adapt(
	build reflect.Value,
	leading []reflect.Value,
	tags []string,
	params bool,
	required ...reflect.StructField,
) any {
	bt := build.Type()
	fields := []reflect.StructField{{Name: "In", Type: reflect.TypeFor[fx.In](), Anonymous: true}}

	for i, tag := range tags {
		fields = append(fields, reflect.StructField{
			Name: "Input" + strconv.Itoa(i),
			Type: bt.In(len(leading) + i),
			Tag:  reflect.StructTag(tag),
		})
	}

	if params {
		fields = append(fields, reflect.StructField{Name: "Params", Type: bt.In(bt.NumIn() - 1)})
	}

	passed := len(fields)
	in := reflect.StructOf(append(fields, required...))

	return reflect.MakeFunc(reflect.FuncOf([]reflect.Type{in}, slices.Collect(bt.Outs()), false),
		func(args []reflect.Value) []reflect.Value {
			values := slices.Clone(leading)

			for i := 1; i < passed; i++ {
				values = append(values, args[0].Field(i))
			}

			return build.Call(values)
		}).Interface()
}
