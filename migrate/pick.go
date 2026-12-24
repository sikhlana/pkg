package migrate

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"go.uber.org/fx"
)

const (
	// definedGroups is the fx group of the names [ProvideGroup] defined. They're strings, so collecting them builds no
	// [Group].
	definedGroups = `group:"migrate:group::supplied"`

	// pickedGroups is the fx group of the [Group] values one runner or start hook named. It's private to it, and
	// pickedParams carries the same tag.
	pickedGroups = `group:"migrate:group::picked"`
)

// picked is a [Group] a runner or start hook named, and its place among the names, since fx shuffles a group.
type picked struct {
	place int
	group *Group
}

// pickedParams is what a runner or start hook takes to migrate the groups it named.
type pickedParams struct {
	fx.In

	Migrator *Migrator
	Picked   []picked `group:"migrate:group::picked"`
}

// pick returns use, whose constructor or invoke takes [pickedParams], with the groups called names. No other group is
// built. It fails startup with [ErrNothingToMigrate] without names, [ErrInvalidName] for an invalid one, and
// [ErrUnknownGroup] for one no group has.
func pick(names []string, use fx.Option) fx.Option {
	if len(names) == 0 {
		return fx.Error(fmt.Errorf("%w: no group is named", ErrNothingToMigrate))
	}

	// The names are checked before use builds anything, and each group is then required, so one that's defined but can't
	// be built fails with what it's missing, where fx gives nil for an optional group either way.
	opts := []fx.Option{
		fx.Invoke(fx.Annotate(func(defined []string) error {
			return checkDefined(names, defined)
		}, fx.ParamTags(definedGroups))),
		use,
	}

	for i, name := range names {
		if err := wiring.CheckName(name); err != nil {
			return fx.Error(err)
		}

		opts = append(opts, fx.Provide(fx.Private, fx.Annotate(
			func(g *Group) picked { return picked{place: i, group: g} },
			fx.ParamTags(NameTag(name)),
			fx.ResultTags(pickedGroups),
		)))
	}

	return wiring.Module(opts...)
}

// checkDefined returns [ErrUnknownGroup], naming the names that aren't in defined, and defined.
func checkDefined(names, defined []string) error {
	unknown := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(defined, name) })

	switch {
	case len(unknown) == 0:
		return nil
	case len(defined) == 0:
		return fmt.Errorf("%w: %s; none defined", ErrUnknownGroup, strings.Join(unknown, ", "))
	default:
		return fmt.Errorf("%w: %s; defined: %s", ErrUnknownGroup, strings.Join(unknown, ", "),
			strings.Join(slices.Sorted(slices.Values(defined)), ", "))
	}
}

// groups returns the groups picked, in the order they were named, having checked them as [Migrator.UpAll] does.
func (p pickedParams) groups() ([]*Group, error) {
	slices.SortFunc(p.Picked, func(a, b picked) int { return cmp.Compare(a.place, b.place) })

	groups := make([]*Group, 0, len(p.Picked))

	for _, one := range p.Picked {
		groups = append(groups, one.group)
	}

	_, err := p.Migrator.plan(groups)

	return groups, err
}
