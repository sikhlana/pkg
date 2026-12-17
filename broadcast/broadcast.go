// Package broadcast delivers messages on topics to every replica of a service, best-effort and at most once, ordered
// per topic, through a backend the operator selects by name, so replicas can keep in-process state such as caches
// and key sets in step. A Broadcaster encodes a value through the broadcast codec chain, frames it and hands the frame
// to the selected backend's publish half; a Receiver, opted in to running by ProvideRunner, unframes what the
// backend's subscribe half delivers and hands each message to every subscriber of its topic, one message at a time
// per topic. Broadcasts go only to topics the app's subscribers subscribe to. Backends carry opaque frames, so a third
// party's backend gets the same contract as the built-in ones.
package broadcast
