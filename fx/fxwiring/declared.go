package fxwiring

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"go.uber.org/fx"
)

// Declare declares name for kind in the module, so operator config may name it where [Wiring.CheckNames] checks
// names of that kind. Declaring a name twice counts once. An invalid name fails startup with [ErrInvalidName], and
// Declare panics on an invalid kind.
func (w Wiring) Declare(kind, name string) fx.Option {
	checkKind("Declare", kind)

	if err := w.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return w.declare(kind, name)
}

// CheckNames checks, while the app is built and so before anything starts, that operator config names only names
// declared for kind in the module, by [Wiring.Declare] or by wiring an instance of that kind. names is a constructor
// taking anything fx can supply, such as the module's Config, and returning the names operator config gives under the
// key section, optionally followed by an error. Each one nothing declared fails startup with an error matching
// [ErrUndeclared], naming its key, <section>.<name>, and the declared names; the errors are joined, and both the keys
// and the declared names come in sorted order. A names that isn't a constructor returning []string, such as one
// returning the config's map itself, fails startup with [ErrInvalidBuild]. CheckNames panics on an invalid kind.
func (w Wiring) CheckNames(kind, section string, names any) fx.Option {
	checkKind("CheckNames", kind)

	if nt := reflect.TypeOf(names); !returns(nt, reflect.TypeFor[[]string]()) {
		return fx.Error(fmt.Errorf("%w: %s: names of %s is %v, not a constructor returning []string, optionally "+
			"followed by an error", ErrInvalidBuild, w.module, section, nt))
	}

	givenTag := fmt.Sprintf(`name:"%s:%s::given"`, w.module, kind)

	return fx.Module(w.module,
		fx.Provide(fx.Private, fx.Annotate(names, fx.ResultTags(givenTag))),
		fx.Invoke(fx.Annotate(func(declared, given []string) error {
			return w.undeclared(kind, section, declared, given)
		}, fx.ParamTags(w.declaredGroup(kind), givenTag))),
	)
}

// declare supplies name into the module's declared group for kind.
func (w Wiring) declare(kind, name string) fx.Option {
	return fx.Supply(fx.Annotate(name, fx.ResultTags(w.declaredGroup(kind))))
}

// declaredGroup is the group of the names declared for kind in the module.
func (w Wiring) declaredGroup(kind string) string {
	return fmt.Sprintf(`group:"%s:%s::declared"`, w.module, kind)
}

// undeclared returns an [ErrUndeclared] error for each name in given that isn't in declared, joined, in sorted order.
func (w Wiring) undeclared(kind, section string, declared, given []string) error {
	declared = sortedSet(declared)

	var errs []error

	for _, name := range sortedSet(given) {
		if _, found := slices.BinarySearch(declared, name); !found {
			errs = append(errs, fmt.Errorf("%w: %s: %s.%s names no declared %s; %s", ErrUndeclared, w.module, section,
				name, kind, declaredList(declared)))
		}
	}

	return errors.Join(errs...)
}

// sortedSet returns names sorted, each once.
func sortedSet(names []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(names)))
}

// declaredList describes declared, sorted, for an error.
func declaredList(declared []string) string {
	if len(declared) == 0 {
		return "none declared"
	}

	return "declared: " + strings.Join(declared, ", ")
}
