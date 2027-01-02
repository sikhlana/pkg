package rediscache

import (
	"errors"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// Config is one instance's redis section of the app's cache config, under the key redis in the instance's entry,
// cache.<name>.redis. The store validates it when it opens, reporting each problem under cache.<name>.redis., so the
// app's store sections mark it validate:"-".
type Config struct {
	// KeyPrefix namespaces the service's values: each lives under the key named by the prefix, "/cache/" and the cache
	// key. Required, and limited to letters, digits, "-", "_" and ".", so no prefix and key can make another's key. A
	// redislock lease lives under the prefix, a colon and its name, which can't hold "/", so a lease and a value never
	// share a key even under the same prefix.
	KeyPrefix string `mapstructure:"key_prefix"`

	// Client is the Redis client the store keeps its values through, built at redisclient's default developer
	// settings.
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

// section holds one instance's Config where an operator writes it, so its problems are keyed
// cache.<name>.redis.<key>.
type section struct {
	Cache map[string]instanceEntry `mapstructure:"cache" validate:"dive"`
}

// instanceEntry is an instance's entry in the cache section, holding its redis section.
type instanceEntry struct {
	Redis Config `mapstructure:"redis"`
}

// validateSection returns every problem with c, the config of the instance name, each under cache.<name>.redis.
func (c Config) validateSection(name string) error {
	return configvalidator.Validate(&section{Cache: map[string]instanceEntry{name: {Redis: c}}})
}
