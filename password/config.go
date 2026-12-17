package password

import (
	"runtime"

	"go.saifmahmud.name/pkg/config/configsize"
)

// DefaultMemory is the memory each hash uses when [Config.Memory] is zero: 64 MiB, RFC 9106's recommendation when
// memory is constrained.
const DefaultMemory = 64 * configsize.MiB

// Config is the operator's argon2id memory and the cap on concurrent hashes. Each zero means its default. It must pass
// its validate tags, as configloader checks when it loads it: [New] trusts it and checks nothing.
type Config struct {
	// Memory is the memory each hash uses, a size such as 64MiB or 67108864, rounded down to whole KiB: 8 MiB to
	// 1 GiB. Zero means [DefaultMemory].
	Memory configsize.Bytes `mapstructure:"memory" validate:"eq=0|gte=8388608,lte=1073741824"`

	// MaxConcurrent caps the hashes and verifications running at once. Zero means [runtime.GOMAXPROCS] at startup,
	// which follows CPUs, not memory: set it against the memory limit on large nodes or without a CPU limit.
	MaxConcurrent int `mapstructure:"max_concurrent" validate:"gte=0"`
}

// memoryKiB returns the memory per hash in KiB, from [DefaultMemory] when Memory is zero.
func (c Config) memoryKiB() uint32 {
	if c.Memory <= 0 {
		return uint32(DefaultMemory >> 10)
	}

	return uint32(c.Memory >> 10) //nolint:gosec // validated to at most 1 GiB
}

// maxConcurrent returns the cap on concurrent hashes, [runtime.GOMAXPROCS] when MaxConcurrent is zero.
func (c Config) maxConcurrent() int {
	if c.MaxConcurrent <= 0 {
		return runtime.GOMAXPROCS(0)
	}

	return c.MaxConcurrent
}
