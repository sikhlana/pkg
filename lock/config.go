package lock

// Config is lock's operator config. An app's lock section embeds it, squashed, beside each connector's section, which
// it marks validate:"-" so a connector the mode doesn't select is never checked.
type Config struct {
	// Mode names the connector whose store keeps the locks. It has no default, so a config that forgets it fails
	// startup rather than locking within one process on a deployment with several replicas.
	Mode string `mapstructure:"mode" validate:"required"`
}
