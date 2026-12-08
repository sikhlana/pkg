package amqpqueue

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/queue"
)

// Module registers the amqp connector, built by New, as amqp for queue's mode to select. It takes Config and an
// amqpclient.Provider from the graph, so the app lists amqpclient.Module beside it. Built but not selected, it makes no
// connection and reads no file.
var Module = fx.Module("amqpqueue",
	queue.ProvideConnector(mode, New),
)
