package queue

import (
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires queue's [Module], brokers, backends, handlers and declared queues.
var wiring = fxwiring.For("queue")

// Module provides [*Brokers] over the brokers [ProvideBroker] declares, each on the backend its entry in [Config]
// resolves to among those the app lists. It registers no backend itself: the app lists [ProvideMemory], a backend module
// or its own, and gives its Config through [ProvideConfig] when it has one. As the app is built, whether or not anything
// sends or receives, it checks the keys under the queue section against the declared brokers, the app's backend sections
// against the listed backends, and every broker's backend; the brokers that handlers, declared queues and runners name;
// that a queue on a broker has one handler; and the keys under each broker's queues against the queues with a handler
// there. It fails with the sentinels each names, opening nothing. It builds no handler [ProvideHandler] registers.
//
// A broker's backend is built once something asks for the broker's sender or its worker. What sends takes *Brokers in
// its constructor and asks for its sender there; receiving also needs [ProvideRunner]. The codecs, and the Logger,
// TracerProvider, MeterProvider and Propagator the graph may hold, as in [WorkerParams], are built only in a command
// that asks for *Brokers, even if it then asks for no sender, or for a broker's worker or runner.
var Module = wiring.Singleton(newWorkerSettings,
	fx.Provide(newRegistry, newShared, newBrokers),
	fx.Invoke(checkBrokers),
	wiring.CheckNames(brokerKind, queueSection, configuredBrokers),
)

// workerSettings is the app's [Settings], apart from what sends, so a command that runs no worker needs none of what an
// [AsSettings] constructor takes.
type workerSettings Settings

// newWorkerSettings returns s as the brokers' workers take it.
func newWorkerSettings(s Settings) workerSettings {
	return workerSettings(s)
}

// nameList describes names, already sorted, for an error: "<state>: a, b", or "none <state>" when there are none.
func nameList(state string, names []string) string {
	if len(names) == 0 {
		return "none " + state
	}

	return state + ": " + strings.Join(names, ", ")
}
