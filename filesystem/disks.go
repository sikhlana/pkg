package filesystem

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/afero"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// diskKind is the kind filesystem declares its disks under, which operator config names.
const diskKind = "disk"

// diskGroup is the private group tag [ProvideDisk] declares disks in, one that's declared twice being there twice.
const diskGroup = `group:"filesystem:disk::provided"`

// ProvideDisk declares the disk name, so operator config may configure it under the filesystem section and
// [Disks.Disk] hands it out. Its driver resolves at startup, as its entry in [Config] says. An invalid name fails
// startup with [ErrInvalidName], and a name declared twice with [ErrDuplicateDisk].
func ProvideDisk(name string) fx.Option {
	return fx.Options(
		wiring.Declare(diskKind, name),
		fx.Supply(fx.Annotate(name, fx.ResultTags(diskGroup))),
	)
}

// disksParams is the input of [Disks]' constructor under fx.
type disksParams struct {
	fx.In

	// Lifecycle opens the disks in use when the app starts and closes them when the app stops.
	Lifecycle fx.Lifecycle

	// Drivers are the drivers registered with [ProvideDriver] and [ProvideLocal].
	Drivers []fxwiring.Factory[Driver] `group:"filesystem:driver::registered"`

	// Disks are the names declared with [ProvideDisk].
	Disks []string `group:"filesystem:disk::provided"`

	// Config is the app's [Config], from [ProvideConfig], or nil, every disk's entry then being empty.
	Config configSource `name:"filesystem:config::provided" optional:"true"`
}

// Disks hands out the app's disks by name, and owns their drivers: each is built when something first asks for its
// disk, opened as the app starts, and closed once as it stops. It's safe for concurrent use.
type Disks struct {
	// disks holds the declared disks by name; names holds their names, sorted.
	disks map[string]*disk
	names []string

	// mu guards running, and every disk's driver and fs. It's never held while a driver opens or closes.
	mu      sync.Mutex
	running bool
}

// disk is a declared disk.
type disk struct {
	name string

	// build builds the disk's driver, and isn't called for a disk that has one.
	build func() (Driver, error)

	// driver is nil until it's built, and fs until something asks for the disk.
	driver Driver
	fs     *FS
}

// Params is [New]'s input, for an app that builds its [Disks] without fx.
type Params struct {
	// Lifecycle opens the disks in use when it starts, and closes them when it stops.
	Lifecycle fx.Lifecycle

	// Drivers are the disks' drivers, by the disks' names, each built and not opened. Each disk needs a driver of its own:
	// one given under two names would be opened twice at once.
	Drivers map[string]Driver
}

// New returns the [Disks] over p.Drivers, opening nothing until p.Lifecycle starts, for an app without fx; [Module]
// builds its own from the disks and drivers the app declares. It fails with [ErrInvalidName] for each name that breaks
// the name rule.
func New(p Params) (*Disks, error) {
	disks := make([]*disk, 0, len(p.Drivers))

	var errs []error

	for _, name := range slices.Sorted(maps.Keys(p.Drivers)) {
		if err := wiring.CheckName(name); err != nil {
			errs = append(errs, err)

			continue
		}

		disks = append(disks, &disk{name: name, driver: p.Drivers[name]})
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return newDisksOver(p.Lifecycle, disks), nil
}

// newDisks returns the [Disks] over p's declared disks, each on the driver its entry resolves to, building none. It
// fails with [ErrDuplicateDriver] for a driver registered twice, with fxwiring's sentinels for a field of the app's
// driver sections that names no registered driver or holds another section type, with [ErrDuplicateDisk] for a disk
// declared twice, and then with each disk's driver that doesn't resolve, joined.
func newDisks(p disksParams) (*Disks, error) {
	var (
		entries  map[string]diskEntry
		sections []fxwiring.Section
	)

	if p.Config != nil {
		entries, sections = p.Config.entries(), p.Config.appSections()
	}

	registered, err := drivers.Index(p.Drivers, sections)
	if err != nil {
		return nil, err
	}

	names := slices.Sorted(slices.Values(p.Disks))

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateDisk, names[i])
		}
	}

	disks, err := resolveDisks(names, entries, registered)
	if err != nil {
		return nil, err
	}

	return newDisksOver(p.Lifecycle, disks), nil
}

// resolveDisks returns the disks named names, each to be built on the driver its entry resolves to among registered,
// joining the failures.
func resolveDisks(
	names []string,
	entries map[string]diskEntry,
	registered map[string]fxwiring.Factory[Driver],
) ([]*disk, error) {
	choices := slices.Collect(maps.Keys(registered))
	disks := make([]*disk, 0, len(names))

	var errs []error

	for _, name := range names {
		driver, err := wiring.Choose(driverKind, filesystemSection+"."+name+".driver", entries[name].driver, choices)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		disks = append(disks, &disk{name: name, build: func() (Driver, error) {
			built, problem := registered[driver].Build(name, entries[name].sections)
			if problem != nil {
				return nil, configvalidator.UnderKey(problem, filesystemSection, name, driver)
			}

			return built, nil
		}})
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return disks, nil
}

// newDisksOver returns the [Disks] over disks, sorted by name.
func newDisksOver(lc fx.Lifecycle, disks []*disk) *Disks {
	d := &Disks{disks: make(map[string]*disk, len(disks)), names: make([]string, 0, len(disks))}

	for _, one := range disks {
		d.disks[one.name] = one
		d.names = append(d.names, one.name)
	}

	lc.Append(fx.StartStopHook(d.start, d.stop))

	return d
}

// Disk returns the disk named name, the same one for every call with the name, building its driver the first time. It
// opens nothing. Ask for it while the app is built, in the constructor of what uses it, so that it opens before its
// user's start hook runs and closes after its user's stop hook has; until it opens, every call to it fails with
// [ErrNotStarted].
//
// It fails with [ErrInvalidName] for a name that breaks the name rule, with [ErrUndeclared] for a disk no code
// declares, with each problem the driver finds in the disk's section, under its key, and with [ErrStarted] while the app
// runs for a disk nothing had asked for.
func (d *Disks) Disk(name string) (*FS, error) {
	if err := wiring.CheckName(name); err != nil {
		return nil, err
	}

	one, ok := d.disks[name]

	if !ok {
		return nil, fmt.Errorf("%w: filesystem: no disk %q is declared; %s", ErrUndeclared, name, d.list())
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if one.fs != nil {
		return one.fs, nil
	}

	if d.running {
		return nil, fmt.Errorf("%w: %q", ErrStarted, name)
	}

	if one.driver == nil {
		driver, err := one.build()
		if err != nil {
			return nil, err
		}

		one.driver = driver
	}

	one.fs = &FS{name: name}

	return one.fs, nil
}

// list describes the declared disks, for an error.
func (d *Disks) list() string {
	if len(d.names) == 0 {
		return "none declared"
	}

	return "declared: " + strings.Join(d.names, ", ")
}

// start opens every disk asked for, all at once. When one fails, those that opened are closed before it returns, since
// fx doesn't stop a hook whose start failed.
func (d *Disks) start(ctx context.Context) error {
	d.mu.Lock()
	d.running = true
	inUse := d.inUse()
	d.mu.Unlock()

	if err := openAll(ctx, inUse); err != nil {
		d.rest()

		return err
	}

	return nil
}

// stop closes every open disk, all at once. Each call to one fails from then on, and asking for a disk nothing had
// asked for fails with [ErrStarted] until it returns.
func (d *Disks) stop(ctx context.Context) error {
	defer d.rest()

	d.mu.Lock()
	inUse := d.inUse()
	d.mu.Unlock()

	return closeAll(ctx, inUse)
}

// inUse returns the disks asked for, sorted by name. d.mu is held.
func (d *Disks) inUse() []*disk {
	var found []*disk

	for _, name := range d.names {
		if one := d.disks[name]; one.fs != nil {
			found = append(found, one)
		}
	}

	return found
}

// rest marks the app as not running, so that a disk nothing had asked for can be asked for again.
func (d *Disks) rest() {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.running = false
}

// openAll opens disks at once, each within ctx, and lets calls through to them once every one is open. The first failure
// ends the others' attempts and is returned, those that opened being closed.
func openAll(ctx context.Context, disks []*disk) error {
	opening, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		attempts sync.WaitGroup
		once     sync.Once
		first    error
	)

	files := make([]afero.Fs, len(disks))
	opened := make([]bool, len(disks))

	for i, one := range disks {
		attempts.Go(func() {
			fs, err := one.driver.Open(opening)
			if err != nil {
				once.Do(func() {
					first = fmt.Errorf("opening disk %s: %w", one.name, err)

					cancel()
				})

				return
			}

			files[i], opened[i] = fs, true
		})
	}

	attempts.Wait()

	if first != nil {
		var toClose []*disk

		for i, one := range disks {
			if opened[i] {
				toClose = append(toClose, one)
			}
		}

		return errors.Join(first, closeAll(ctx, toClose))
	}

	for i, one := range disks {
		one.fs.files.Store(&files[i])
	}

	return nil
}

// closeAll stops letting calls through to disks, then closes them at once, each within ctx, joining the failures.
func closeAll(ctx context.Context, disks []*disk) error {
	for _, one := range disks {
		one.fs.files.Store(nil)
	}

	errs := make([]error, len(disks))

	var closing sync.WaitGroup

	for i, one := range disks {
		closing.Go(func() {
			if err := one.driver.Close(ctx); err != nil {
				errs[i] = fmt.Errorf("closing disk %s: %w", one.name, err)
			}
		})
	}

	closing.Wait()

	return errors.Join(errs...)
}
