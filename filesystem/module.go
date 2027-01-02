package filesystem

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires filesystem's Module, its disks and its drivers.
var wiring = fxwiring.For("filesystem")

// Module provides [*Disks] over the disks [ProvideDisk] declares, each on the driver its entry in [Config] resolves to
// among those the app lists. It registers no driver itself: the app lists [ProvideLocal], [ProvideMemory], a driver
// module or its own, and gives its Config through [ProvideConfig] when it has one. As the app is built, whether or not
// anything asks for a disk, it checks the keys under the filesystem section against the declared disks, the app's driver
// sections against the listed drivers, and every disk's driver, failing with the sentinels each names.
//
// What keeps files takes *Disks in its constructor and asks for its disk there, so the disk opens before its own start
// hook runs and closes after its stop hook has.
var Module = wiring.Module(
	fx.Provide(newDisks),
	fx.Invoke(func(*Disks) {}),
	wiring.CheckNames(diskKind, filesystemSection, configuredDisks),
)
