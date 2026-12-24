package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// TargetsFunc lists the databases of a [Group] found at run time, such as one per tenant. It's called when the group's
// turn comes, so it can read a table an earlier group's migrations create.
type TargetsFunc func(ctx context.Context) ([]Target, error)

// Spec is where a group's migrations go, and the sets that go there. [ProvideGroup]'s constructor returns it. Exactly
// one of DB and Targets is set.
type Spec struct {
	// DB is the group's one database. It stays the app's to close.
	DB *sql.DB

	// Targets lists the group's databases, each opened for its turn and closed after it.
	Targets TargetsFunc

	// Sets are applied to each database in order, so a set whose tables refer to another's comes after it. They share one
	// dialect, and have distinct names and version tables. Another group's sets for the same database need names and
	// tables of their own too, which nothing checks: of two sets sharing a table, the second finds its versions recorded
	// and runs nothing.
	Sets []Set
}

// Group is a [Spec] under the name that runners, start hooks, errors and logs give it.
type Group struct {
	Spec

	// Name is unique in an app. It names the group's database too, in logs and spans, when it has only one.
	Name string
}

// plan is a [Group] whose sets passed their checks.
type plan struct {
	*Group

	batch batch
}

// NameTag returns the fx name tag [ProvideGroup] provides the group name under, as a [*Group].
func NameTag(name string) string {
	return wiring.NameTag("group", name)
}

// ProvideGroup defines the group name, for [ProvideRunner] and [ProvideStartHook] to name. constructor takes any
// parameters fx can supply, and returns a [Spec], optionally followed by an error; anns are applied to it, such as
// fx.ParamTags to take a named pool. It runs only in a command that names the group, so defining a group in the options
// every command shares opens nothing.
//
// An invalid name fails startup with [ErrInvalidName], a constructor of another shape with [ErrInvalidBuild], and a name
// given twice with fx's error.
func ProvideGroup(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return fx.Options(
		wiring.Instance(name, constructor, newGroup,
			fxwiring.SpecAnnotations(anns...),
			fxwiring.ResultTags(NameTag(name))),
		fx.Supply(fx.Annotate(name, fx.ResultTags(definedGroups))),
	)
}

// newGroup returns spec under name.
func newGroup(name string, spec Spec) *Group {
	return &Group{Name: name, Spec: spec}
}

// UpAll applies groups in the order given. A group with one database has its sets applied in order, as [Migrator.Up]
// does, up to the first that fails. One that lists its databases has them migrated as [Migrator.UpEach] does, so one that
// fails doesn't stop the rest; failing to list them fails the group, and an empty list succeeds.
//
// The first group that fails ends the run, since a later one can depend on it. The error names it, and the groups not
// run. Once ctx ends no further group or set starts, and the error matches ctx's.
//
// Everything is checked before any database is used, and every problem reported, joined: a group with both a DB and
// Targets, or neither ([ErrInvalidGroup]), each set, as [Set.Check] does, a group's sets not sharing a dialect
// ([ErrMixedDialects]) or sharing a name or table ([ErrDuplicateSet]), a dialect without a lock ([ErrNoLocker]), and no
// groups, or one without sets ([ErrNothingToMigrate]).
func (m *Migrator) UpAll(ctx context.Context, groups ...*Group) error {
	return m.upAll(ctx, slog.LevelInfo, groups)
}

// upAll is [Migrator.UpAll], logging what it found nothing to do for at idle.
func (m *Migrator) upAll(ctx context.Context, idle slog.Level, groups []*Group) error {
	plans, err := m.plan(groups)
	if err != nil {
		return err
	}

	for i, p := range plans {
		if ctx.Err() != nil {
			return fmt.Errorf("%w: %w", notRun(plans[i:]), endedError(ctx))
		}

		err = m.upGroup(ctx, idle, p)
		if err != nil {
			return errors.Join(fmt.Errorf("group %q: %w", p.Name, err), notRun(plans[i+1:]))
		}
	}

	return nil
}

// notRun returns an error naming plans' groups, or nil without any.
func notRun(plans []plan) error {
	if len(plans) == 0 {
		return nil
	}

	names := make([]string, 0, len(plans))

	for _, p := range plans {
		names = append(names, p.Name)
	}

	return fmt.Errorf("groups not run: %s", strings.Join(names, ", "))
}

// plan checks groups, as [Migrator.UpAll] says.
func (m *Migrator) plan(groups []*Group) ([]plan, error) {
	if len(groups) == 0 {
		return nil, fmt.Errorf("%w: no groups", ErrNothingToMigrate)
	}

	var errs []error

	plans := make([]plan, 0, len(groups))

	for _, g := range groups {
		b, err := m.check(g.Sets)

		err = errors.Join(g.checkDestination(), err)
		if err != nil {
			errs = append(errs, fmt.Errorf("group %q: %w", g.Name, err))
		}

		plans = append(plans, plan{Group: g, batch: b})
	}

	return plans, errors.Join(errs...)
}

// checkDestination returns [ErrInvalidGroup] unless the group has exactly one of a database and a list of them.
func (g *Group) checkDestination() error {
	switch {
	case g.DB != nil && g.Targets != nil:
		return fmt.Errorf("%w: both DB and Targets are set", ErrInvalidGroup)
	case g.DB == nil && g.Targets == nil:
		return fmt.Errorf("%w: neither DB nor Targets is set", ErrInvalidGroup)
	default:
		return nil
	}
}

// upGroup applies p's sets to its database, or to each database it lists.
func (m *Migrator) upGroup(ctx context.Context, idle slog.Level, p plan) error {
	if p.Targets == nil {
		_, err := m.upSets(ctx, handle{db: p.DB, name: p.Name, logger: m.logger, idle: idle}, p.batch)

		return err
	}

	targets, err := p.Targets(ctx)
	if err != nil {
		return fmt.Errorf("listing databases: %w", stoppedError(ctx, err))
	}

	_, err = m.upTargets(ctx, m.logger.With(slog.String("group", p.Name)), idle, p.batch, targets)

	return err
}

// upSets applies b's sets to h in order, until one fails or ctx ends, and returns how many files it applied.
func (m *Migrator) upSets(ctx context.Context, h handle, b batch) (int, error) {
	var applied int

	for _, set := range b.sets {
		if ctx.Err() != nil {
			return applied, fmt.Errorf("set %q not run: %w", set.name, endedError(ctx))
		}

		res, err := m.up(ctx, h, set, b.locker)
		applied += len(res.Applied)

		if err != nil {
			return applied, err
		}
	}

	return applied, nil
}
