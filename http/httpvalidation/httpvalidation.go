// Package httpvalidation validates request values for an fx app's routers and plain net/http handlers. Validators plug
// in once for the whole app through ValidatorGroup, and every validator that supports a value runs on it: Module
// plugs in the struct validator, which checks validate tags with the custom rules plugged in through RuleGroup, and
// the protobuf subpackage plugs in protovalidate. A failure is an *Error, which
// http/httpproblem renders as a 422 problem naming each failing field as the client sent it. The package imports
// neither Echo nor a router; http/httprouter collects the groups and validates through them.
package httpvalidation
