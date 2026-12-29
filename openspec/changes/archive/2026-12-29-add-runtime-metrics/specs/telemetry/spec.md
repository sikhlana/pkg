# Spec Delta

## ADDED Requirements

### Requirement: Go runtime metrics are exported with the app's metrics

With metric export enabled and no supplied provider, the module SHALL export the Go runtime metrics of OpenTelemetry's
semantic conventions: memory used, bytes and objects allocated, the garbage collector's heap goal, goroutine count,
processor limit, GOGC and scheduling delay, and the memory limit when one is set. It SHALL do so without being asked,
whether or not anything in the app takes the meter provider.

#### Scenario: Listing the module is enough
- **WHEN** an endpoint is configured, the app lists the metric module, nothing in it takes the meter provider, and it
  starts and stops
- **THEN** the collector has received `go.memory.used`, `go.memory.allocated`, `go.memory.allocations`,
  `go.memory.gc.goal`, `go.goroutine.count`, `go.processor.limit`, `go.config.gogc` and `go.schedule.duration`

#### Scenario: A memory limit is set
- **WHEN** metric export is enabled and the process's Go memory limit is 1 GiB
- **THEN** the collector receives `go.memory.limit` with the value 1073741824

#### Scenario: No memory limit
- **WHEN** metric export is enabled and the process has no Go memory limit
- **THEN** the collector receives the other runtime metrics and no `go.memory.limit`

#### Scenario: Over gRPC
- **WHEN** the app wires the metric gRPC exporter, an endpoint is configured, and the app starts and stops
- **THEN** a gRPC metrics service at the endpoint has received `go.goroutine.count` and `go.schedule.duration`

### Requirement: Garbage collection detail is opt-in through the environment

With metric export enabled and no supplied provider, the module SHALL export each of `go.memory.gc.cycles`,
`go.cpu.time` and `go.memory.gc.pause.duration` when `OTEL_GO_X_RUNTIME_METRICS_OPTIN`, a comma-separated list, names
it, and SHALL NOT export it otherwise.

#### Scenario: Named in the variable
- **WHEN** metric export is enabled, `OTEL_GO_X_RUNTIME_METRICS_OPTIN` is
  `go.memory.gc.cycles,go.cpu.time,go.memory.gc.pause.duration`, and a garbage collection has run
- **THEN** the collector receives all three, beside the metrics exported without the variable

#### Scenario: Not named
- **WHEN** metric export is enabled and `OTEL_GO_X_RUNTIME_METRICS_OPTIN` is unset
- **THEN** the collector receives none of the three

### Requirement: A supplied meter provider gets no Go runtime metrics

When the app supplies a meter provider, the module SHALL record no Go runtime metrics through it.

#### Scenario: A supplied provider
- **WHEN** the app supplies a recording meter provider, and starts and stops
- **THEN** the supplied provider has recorded no metric whose name starts with `go.`

### Requirement: Metric settings are checked whether or not the provider is taken

Without a supplied provider, listing the metric module SHALL be enough for a metric setting it rejects to fail startup,
whether or not anything in the app takes the meter provider.

#### Scenario: An unsupported exporter in an app that records nothing
- **WHEN** the app lists the metric module, nothing in it takes the meter provider, no endpoint is configured, and
  `OTEL_METRICS_EXPORTER` is `prometheus`
- **THEN** startup fails with the unsupported-exporter error, naming `prometheus`

## MODIFIED Requirements

### Requirement: An unsupported exporter or malformed endpoint variable fails startup

When the module builds a provider and `OTEL_SDK_DISABLED` isn't `true`, an `OTEL_TRACES_EXPORTER` listing anything but `otlp` (or `none` alone) SHALL fail startup, endpoint or not. With export otherwise on, so SHALL an endpoint variable the exporter reads that isn't an HTTP or HTTPS URL with a host. The error SHALL match an exported sentinel and name the variable. The exporter reads the per-signal variable, else the generic one, neither beside a config endpoint; any other SHALL NOT fail startup.

#### Scenario: An unsupported exporter
- **WHEN** `OTEL_TRACES_EXPORTER` is `console` and no endpoint is configured
- **THEN** startup fails with the unsupported-exporter error

#### Scenario: A list naming another exporter
- **WHEN** `OTEL_TRACES_EXPORTER` is `otlp,console`
- **THEN** startup fails with the unsupported-exporter error, naming `console`

#### Scenario: A malformed endpoint variable
- **WHEN** `OTEL_EXPORTER_OTLP_ENDPOINT` is `collector :4318`
- **THEN** startup fails with the invalid-endpoint-variable error, and nothing is exported to localhost

#### Scenario: A malformed variable that won't be read
- **WHEN** `OTEL_EXPORTER_OTLP_ENDPOINT` is `collector :4318` and `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` names a valid collector
- **THEN** the app starts and exports to that collector

### Requirement: A metric exporter that can't be built fails building the app

The metric exporter SHALL be built when the meter provider is, so TLS files it can't read SHALL fail building the app, before it starts, rather than starting it, whether or not anything in the app takes the provider.

#### Scenario: A CA file that doesn't exist
- **WHEN** the config enables TLS with a CA file that doesn't exist, beside an `https` endpoint, and the app lists the metric module without taking the meter provider
- **THEN** building the app fails, and the app never starts

### Requirement: An unreachable collector never fails the app

Startup SHALL succeed when the collector is unreachable. Failed exports SHALL be logged and SHALL NOT stop the app. On stop, buffered spans SHALL be flushed within three quarters of the time left to stop; a flush or shutdown failure SHALL be logged and SHALL NOT make stopping fail.

#### Scenario: Nothing listening
- **WHEN** the endpoint names a port nothing listens on
- **THEN** the app starts, runs, and stops without error, and a warning about the failed export is logged

#### Scenario: Flushed on stop
- **WHEN** a span ends just before the app stops, with the collector reachable
- **THEN** the collector has received it by the time stopping returns

#### Scenario: A collector that hangs on stop
- **WHEN** the collector accepts connections but never answers, spans are waiting, and the app stops
- **THEN** stopping returns within the timeout, without an error, and a warning is logged

### Requirement: An unreachable collector never fails the app's metrics

Startup SHALL succeed when the collector is unreachable. A failed metric export SHALL be logged at warning level through the app's logger and SHALL NOT stop the app or the exports that follow. On stop, the module SHALL collect and export once more, within three quarters of the time left to stop, then shut the exporter down; a failure SHALL be logged and SHALL NOT make stopping fail.

#### Scenario: Nothing listening
- **WHEN** the endpoint names a port nothing listens on
- **THEN** the app starts, runs and stops without error, and a warning about the failed export is logged

#### Scenario: Flushed on stop
- **WHEN** a counter is incremented just before the app stops, with the collector reachable and the default export interval
- **THEN** the collector has received the increment by the time stopping returns

#### Scenario: A collector that hangs on stop
- **WHEN** the collector accepts connections but never answers, and the app stops with a one-second stop timeout
- **THEN** stopping returns within the timeout, without an error

#### Scenario: A dead collector while traces export too
- **WHEN** metrics and traces both export over gRPC, nothing listens at the endpoint, more spans are waiting than one export takes, and the app stops
- **THEN** stopping returns within the timeout, without an error

#### Scenario: Only the traces' collector is dead
- **WHEN** nothing listens at the traces endpoint, the metrics endpoint names a working collector, a counter is incremented, a span has ended, and the app stops
- **THEN** the metrics collector has received the increment by the time stopping returns

#### Scenario: A slow collector on stop
- **WHEN** a counter is incremented, the collector takes a third of the stop timeout to answer the final metric export, and the app stops
- **THEN** the collector has received the increment by the time stopping returns
