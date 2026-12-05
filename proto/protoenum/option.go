package protoenum

// Option replaces the rule deciding which values of E a projection admits. It doesn't narrow the
// rule before it: the last Option given to Project decides.
type Option[E Enum] func(admit func(E) bool) func(E) bool

// IncludingZero admits every value of E, zero included, for consumers that publish every value the
// wire accepts, such as an OpenAPI enum or a list filter.
func IncludingZero[E Enum]() Option[E] {
	return func(func(E) bool) func(E) bool {
		return func(E) bool { return true }
	}
}

// Permitting admits exactly the values of E that permitted accepts, zero included if it accepts
// zero. Write permitted as an exhaustive switch over E, so a value later added to the enum forces a
// decision rather than slipping into the projection.
func Permitting[E Enum](permitted func(E) bool) Option[E] {
	return func(func(E) bool) func(E) bool {
		return permitted
	}
}
