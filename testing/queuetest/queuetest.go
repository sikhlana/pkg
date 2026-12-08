// Package queuetest holds test doubles for code that uses queue. Spy stands in for the app's queue.Sender and records
// what the code under test sends. Hub links several apps in one test as services on one broker: each registers the
// Hub's connector, and their messages reach each other through queue's real core and policy, without a broker, with
// the dead letters a test can inspect.
package queuetest
