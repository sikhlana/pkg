package httppagination

import "go.saifmahmud.name/pkg/config/configvalue"

// Config is the operator's cursor signing settings.
type Config struct {
	// Keys are the cursor signing keys, each a literal or a file: URI, used byte for byte as given. The first signs;
	// every key verifies.
	Keys []configvalue.Bytes `mapstructure:"keys" validate:"required,min=1"`
}
