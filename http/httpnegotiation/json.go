package httpnegotiation

import "go.saifmahmud.name/pkg/codec"

// JSON is codec.JSON, the standard codec for application/json, on encoding/json, at order 100. Module plugs it in.
// Prefer codec.JSON in new code.
type JSON = codec.JSON
