package queuetest

import "go.saifmahmud.name/pkg/queue"

// Hub is an in-memory broker for tests: queue's own Memory, under the name a test reaches for. Every connector it
// hands out reaches the same queues, so apps that register its connector act as services on one broker, with queue's
// real core and policy:
//
//	hub := &queuetest.Hub{}
//
//	queue.ProvideConnector("memory", hub.Connector)
//
// Hub.DeadLetters returns what a handler gave up on. A send succeeds only while some app's worker receives the queue,
// so the receiving app starts before the first send. Its zero value is ready to use and safe for concurrent use;
// separate Hubs share nothing.
type Hub = queue.Memory
