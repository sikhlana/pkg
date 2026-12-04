// Package httphealth serves liveness and readiness probes for an fx app. Readiness runs the app's own checks and
// follows every httpserver server the command runs, failing until they serve and from the moment they start draining.
// The probes answer on a dedicated health server, which keeps answering until the app's other servers have drained,
// and can be mounted on the app's own servers too.
package httphealth
