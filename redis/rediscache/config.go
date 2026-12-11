package rediscache

import (
	"errors"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// Config is one redis instance's section of the app's cache config, under the key redis.<name>. The store validates
// it when it opens, reporting each problem under redis.<name>., so the app's section marks its map validate:"-".
type Config struct {
	// KeyPrefix namespaces the service's values: each lives under the key named by the prefix, "/cache/" and the cache
	// key. Required, and limited to letters, digits, "-", "_" and ".", so no prefix and key can make another's key. A
	// redislock lease lives under the prefix, a colon and its name, which can't hold "/", so a lease and a value never
	// share a key even under the same prefix.
	KeyPrefix string `mapstructure:"key_prefix"`

	// Client is the Redis client the store keeps its values through.
	Client redisclient.Config `mapstructure:"client"`
}

// Validate returns every problem, joined, each under its key: a missing key_prefix, as a required tag reports it, an
// invalid one with [ErrInvalidKeyPrefix], and the client's own problems.
func (c Config) Validate() error {
	return errors.Join(configvalidator.ValidateField(&c, &c.Client), prefixProblem(c.KeyPrefix))
}

// prefixProblem returns prefix's problem, keyed from the section, or nil: missing, as a required tag reports it, or
// invalid, with [ErrInvalidKeyPrefix].
func prefixProblem(prefix string) error {
	switch {
	case prefix == "":
		return &configvalidator.Error{Key: "key_prefix", Err: &configvalidator.RuleError{Tag: "required"}}
	case !plain(prefix):
		return &configvalidator.Error{Key: "key_prefix", Err: ErrInvalidKeyPrefix}
	default:
		return nil
	}
}

// namespace returns the start every cache key of the service shares, the prefix and the cache segment. "/" is a
// separator no prefix and no redislock name can hold, and SCAN's glob treats as a plain character.
func (c Config) namespace() string {
	return c.KeyPrefix + "/cache/"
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

// Configs is the app's redis section: one [Config] per instance, by instance name. The app provides it from its cache
// config, under the key redis, marked validate:"-".
type Configs map[string]Config

// section holds one instance's Config under its key in cache's config, so problems are reported as an operator writes
// them.
type section struct {
	Redis map[string]Config `mapstructure:"redis" validate:"dive"`
}

// validate returns every problem with the instance name's cfg, each under redis.<name>. A failed validate tag in the
// client's settings, such as a negative timeout, stops the walk reaching [Config.Validate], so the prefix's problem is
// added here too, once, and one report lists them all.
func validate(name string, cfg Config) error {
	err := configvalidator.Validate(&section{Redis: map[string]Config{name: cfg}})

	p, ok := prefixProblem(cfg.KeyPrefix).(*configvalidator.Error) //nolint:errorlint // prefixProblem returns one.

	if !ok {
		return err
	}

	keyed := &configvalidator.Error{Key: "redis." + name + "." + p.Key, Err: p.Err}

	for _, e := range leaves(err) {
		if e.Error() == keyed.Error() {
			return err
		}
	}

	return errors.Join(err, keyed)
}

// leaves returns every *configvalidator.Error in err's tree.
func leaves(err error) []*configvalidator.Error {
	if e, ok := err.(*configvalidator.Error); ok { //nolint:errorlint // Leaves match exactly; the walk unwraps.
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
