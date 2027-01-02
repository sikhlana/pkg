package docs

import "io"

// backends is where a module that declares backends or named instances is wired.
const backends = "Declare its backends and named instances, such as lock.ProvideMemory(), queue.ProvideMemory(), " +
	"queue.ProvideBroker, broadcast.ProvideLocal(), cache.ProvideMemory(), cache.ProvideInstance, " +
	"dialer.ProvideNative(), filesystem.ProvideLocal(), filesystem.ProvideDisk, httpratelimit.DeclareLimiter or " +
	"jwt.DeclareIssuer, in the shared tiers of internal/app/app.go (InfrastructureModules, DomainModules, " +
	"ServiceModules), so every command's graph declares what the one config file names. No module registers a backend " +
	"implicitly: list the local or in-memory one you want, and the key that picks, which is lock's store, the backend " +
	"of broadcast, a queue broker or a dialer, a cache instance's store, or a disk's driver, resolves to it when it's " +
	"the only one listed."

// Placement returns where a module's wiring goes in a scaffold pkg new wrote, by its package name, for the modules
// whose wiring has a set place there.
func Placement(pkg string) (string, bool) {
	switch pkg {
	case "httpaccesslog":
		return "httpaccesslog.Module goes in InfrastructureModules() in internal/app/app.go. Each logged server adds its " +
			"own access log in its package: httpaccesslog.ProvideMiddleware(public.Name, constructor) in " +
			"internal/public/module.go, or private.Name in internal/private. Its httpaccesslog.Config is a field of that " +
			"server's Config, such as AccessLog under access_log, which the constructor puts in the Spec beside the names " +
			"in Settings.Show, for values safe on every route. A handler lists the names safe on its own routes where it " +
			"registers them, with httpaccesslog/route: g.Use(route.Show(\"id\")) at the top of its Register, or " +
			"route.Show ahead of one route's guard.", true
	case "httphealth":
		return "Readiness checks go in DomainModules() in internal/app/app.go: httphealth.ProvideCheck(\"<name>\", " +
			"constructor), the constructor taking the dependency and returning its ping as an httphealth.CheckFunc. " +
			"httphealth.Module, with its component name and version, is in InfrastructureModules() already, and " +
			"serve lists httphealth.ProvideRunner() among its runners in cmd/serve.go.", true
	case "httpserver":
		return "Server middleware goes in the server's package: httpserver.ProvideMiddleware(public.Name, constructor) " +
			"in internal/public/module.go, or private.Name in internal/private. A command runs a server by listing " +
			"httpserver.ProvideRunner(Name) among its runners, as serve does in cmd/serve.go. httpserver.Module is in " +
			"InfrastructureModules() already.", true
	case "httprouter":
		return "Each server is a package of its own, as internal/public is, declaring it with " +
			"httprouter.ProvideServer and listing every handler constructor it serves; its Config is a field of " +
			"internal/config.Config, with its default in internal/config/defaults.go. A handler package's own Module " +
			"goes in ServiceModules(). httprouter.Module is in InfrastructureModules() already; pkg docs layout has " +
			"the recipes for a handler and a server.", true
	case "kernelrun":
		return "A one-shot command or a background loop registers with kernelrun.ProvideRunner in the owning " +
			"package's runner.go, with a DefaultRunnerName constant and its own ProvideRunner(); the command that runs " +
			"it lists that ProvideRunner() among its runners in cmd/.", true
	case "telemetry":
		return "Exporters and globals go in InfrastructureModules() in internal/app/app.go, beside telemetry.Module " +
			"and trace.Module (and metric.Module in an HTTP service): each exporter's ProvideExporter(), aliasing the " +
			"two otlpgrpc packages, and telemetry.InstallGlobals for third-party code that reads OpenTelemetry's " +
			"globals.", true
	case "lock", "queue", "broadcast", "cache", "tieredcache", "redislock", "rediscache", "redisbroadcast",
		"amqpqueue", "httpratelimit", "httpauth", "dialer", "sshdialer", "socks5dialer", "filesystem", "sshfilesystem":
		return backends, true
	default:
		return "", false
	}
}

// WritePlacement writes where a module's wiring goes in a scaffold, after its Usage, when it has a set place.
func WritePlacement(w io.Writer, pkg string) error {
	text, ok := Placement(pkg)

	if !ok {
		return nil
	}

	return write(w, "\n## In a pkg new scaffold\n\n"+text)
}
