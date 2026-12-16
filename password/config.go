package password

import (
	"runtime"

	"go.saifmahmud.name/pkg/config/configsize"
)

const (
	// DefaultMemory is the memory each hash uses when [Config.Memory] is zero: 64 MiB, RFC 9106's recommendation
	// when memory is constrained.
	DefaultMemory = 64 * configsize.MiB

	// DefaultIterations is the number of passes over memory when [Config.Iterations] is zero.
	DefaultIterations = 3

	// DefaultParallelism is the number of lanes when [Config.Parallelism] is zero.
	DefaultParallelism = 4
)

// Config is the operator's argon2id cost parameters and the cap on concurrent hashes. Each zero means its default. It
// must pass its validate tags, as configloader checks when it loads it: [New] trusts it and checks nothing.
type Config struct {
	// Memory is the memory each hash uses, a size such as 64MiB or 67108864, rounded down to whole KiB: 8 MiB to
	// 1 GiB. Zero means [DefaultMemory].
	Memory configsize.Bytes `mapstructure:"memory" validate:"eq=0|gte=8388608,lte=1073741824"`

	// Iterations is the number of passes over memory, up to 16. Zero means [DefaultIterations].
	Iterations int `mapstructure:"iterations" validate:"gte=0,lte=16"`

	// Parallelism is the number of lanes, up to 255. Zero means [DefaultParallelism].
	Parallelism int `mapstructure:"parallelism" validate:"gte=0,lte=255"`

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

// iterations returns the number of passes, [DefaultIterations] when Iterations is zero.
func (c Config) iterations() uint32 {
	if c.Iterations <= 0 {
		return DefaultIterations
	}

	return uint32(c.Iterations) //nolint:gosec // validated to at most 16
}

// parallelism returns the number of lanes, [DefaultParallelism] when Parallelism is zero.
func (c Config) parallelism() uint8 {
	if c.Parallelism <= 0 {
		return DefaultParallelism
	}

	return uint8(c.Parallelism) //nolint:gosec // validated to at most 255
}

// maxConcurrent returns the cap on concurrent hashes, [runtime.GOMAXPROCS] when MaxConcurrent is zero.
func (c Config) maxConcurrent() int {
	if c.MaxConcurrent <= 0 {
		return runtime.GOMAXPROCS(0)
	}

	return c.MaxConcurrent
}
