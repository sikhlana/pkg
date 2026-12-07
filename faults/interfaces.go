package faults

import "errors"

// Categorizer is an error that reports the Category of its failure.
type Categorizer interface {
	error
	Category() Category
}

// FaultCoder is an error that reports its fault's code: the store's raw code, such as a SQLSTATE or a Redis reply's
// code word, or a fixed name for a failure the client raised itself, such as NO_ROWS. The method isn't named Code so
// that a fault returned unhandled from an HTTP handler doesn't hand its code to the problem.
type FaultCoder interface {
	error
	FaultCode() string
}

// CategoryOf returns the Category of the outermost error in err's chain that implements Categorizer, and false when
// none does.
func CategoryOf(err error) (Category, bool) {
	c, ok := errors.AsType[Categorizer](err)

	if !ok {
		return Unknown, false
	}

	return c.Category(), true
}

// CodeOf returns the fault code of the outermost error in err's chain that implements FaultCoder, and false when none
// does.
func CodeOf(err error) (string, bool) {
	c, ok := errors.AsType[FaultCoder](err)

	if !ok {
		return "", false
	}

	return c.FaultCode(), true
}
