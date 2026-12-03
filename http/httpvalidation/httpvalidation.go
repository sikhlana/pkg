// Package httpvalidation validates request values for an fx app's routers and plain net/http handlers. A built-in
// struct validator checks a struct's validate tags, custom rules plug in once for the whole app through RuleGroup,
// and validators such as the protobuf one plug in through ValidatorGroup. A failure is an *Error, which
// http/httpproblem renders as a 422 problem naming each failing field as the client sent it. The package imports
// neither Echo nor a router; http/httprouter collects the groups and validates through them.
package httpvalidation
