// Package queue sends messages to named queues and has each handled at least once by one consumer, through the brokers
// an app declares, each on a backend the operator picks by name, so services can hand work to each other durably.
// [Brokers] hands out each broker's sender, a [Producer], which encodes a value through the queue codec chain and hands
// it to the broker's backend, returning once the broker has it; a [Worker] per broker, opted in to running by
// [ProvideRunner], pulls messages from each of its queues with a handler, decodes them into the handler's type and runs
// it. The retry, timeout, lease and dead-letter policy belongs to the core, the same for every backend: a backend
// carries out broker mechanics only, fetching, settling and renewing messages.
//
// Delivery is at least once, in no guaranteed order, so handlers are idempotent; [DeliveryFrom] gives a handler the
// message's stable ID to key on.
package queue
