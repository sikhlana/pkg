// Package broadcasttest holds test doubles for code that uses broadcast. Spy stands in for the app's broadcast.Sender
// and records what the code under test broadcasts. Hub links several apps in one test as replicas of one service: each
// registers the Hub's connector, and their broadcasts reach each other through broadcast's real core, its frame, its
// echo drop and its delivery rules included, without Redis or HTTP.
package broadcasttest
