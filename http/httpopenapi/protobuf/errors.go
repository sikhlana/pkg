package protobuf

import "errors"

// ErrNotMessage is a type given to a Source's Describer that isn't a proto message. httpopenapi asks Describes first,
// so it never passes one. Carries the type.
var ErrNotMessage = errors.New("not a protobuf message")
