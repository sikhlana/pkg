package redisbroadcast

import (
	"errors"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// Config is the redis connector's section of the app's broadcast config, under the key redis. The connector validates
// it when one of its halves opens, reporting each problem under redis., so the app's section marks it validate:"-".
type Config struct {
	// ChannelPrefix namespaces the service's channels: each topic travels on the channel named by the prefix, a colon
	// and the topic. Required, and limited to letters, digits, "-", "_" and ".", so no prefix and topic can make
	// another's channel.
	ChannelPrefix string `mapstructure:"channel_prefix"`

	// Client is the Redis client both halves connect with, so publishing and subscribing always reach the same Redis.
	Client redisclient.Config `mapstructure:"client"`
}

// Validate returns every problem, joined, each under its key: a missing channel_prefix, as a required tag reports it,
// an invalid one with ErrInvalidChannelPrefix, and the client's own problems.
func (c Config) Validate() error {
	return errors.Join(configvalidator.ValidateField(&c, &c.Client), prefixProblem(c.ChannelPrefix))
}

// prefixProblem returns prefix's problem, keyed from the section, or nil: missing, as a required tag reports it, or
// invalid, with ErrInvalidChannelPrefix.
func prefixProblem(prefix string) error {
	switch {
	case prefix == "":
		return &configvalidator.Error{Key: "channel_prefix", Err: &configvalidator.RuleError{Tag: "required"}}
	case !plain(prefix):
		return &configvalidator.Error{Key: "channel_prefix", Err: ErrInvalidChannelPrefix}
	default:
		return nil
	}
}

// channel returns the channel topic travels on.
func (c Config) channel(topic string) string {
	return c.ChannelPrefix + ":" + topic
}

// plain reports whether s holds only ASCII letters, digits, "-", "_" and ".".
func plain(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}

	return true
}

// section holds Config under its key in broadcast's config, so problems are reported as an operator writes them.
type section struct {
	Redis Config `mapstructure:"redis"`
}

// validate returns every problem with cfg, each under redis. A failed validate tag in the client's settings, such as a
// negative timeout, stops the walk reaching Config.Validate, so the prefix's problem is added here too, once, and one
// report lists them all.
func validate(cfg Config) error {
	err := configvalidator.Validate(&section{Redis: cfg})

	p, ok := prefixProblem(cfg.ChannelPrefix).(*configvalidator.Error) //nolint:errorlint // prefixProblem returns one.

	if !ok {
		return err
	}

	keyed := &configvalidator.Error{Key: "redis." + p.Key, Err: p.Err}

	for _, e := range leaves(err) {
		if e.Error() == keyed.Error() {
			return err
		}
	}

	return errors.Join(err, keyed)
}

// leaves returns every *configvalidator.Error in err's tree.
func leaves(err error) []*configvalidator.Error {
	if e, ok := err.(*configvalidator.Error); ok { //nolint:errorlint // A leaf is matched exactly; the tree is walked below.
		return []*configvalidator.Error{e}
	}

	var out []*configvalidator.Error

	switch u := err.(type) { //nolint:errorlint // Unwrapping one level at a time is the walk.
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			out = append(out, leaves(child)...)
		}
	case interface{ Unwrap() error }:
		out = append(out, leaves(u.Unwrap())...)
	}

	return out
}
