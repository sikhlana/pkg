# configsize

A config field type for a byte size that the operator writes with an SI or IEC unit, such as 64MiB or 64MB, or as a number of bytes. It's an integer underneath, so validate tags still compare the number of bytes.

## Configuration

`configsize` has no Config of its own. Bytes is a field in other modules' Configs, and an operator sets it like any other key, from the config file or the environment. What its text means:

| Text | Result |
|------|--------|
| 1048576 | 1048576 bytes: a number without a unit is bytes |
| 64MB | 64000000 bytes: KB, MB, GB, TB, PB and EB are powers of 1000 |
| 64MiB | 67108864 bytes: KiB, MiB, GiB, TiB, PiB and EiB are powers of 1024 |
| 64M, 64k | 64000000 and 64000 bytes: the trailing B may be left out |
| 64Mi, 64Ki | 67108864 and 65536 bytes |
| 64 mib, 64mb | 67108864 and 64000000 bytes: units match ignoring case, and a space may come before the unit |
| 1.5KiB | 1536 bytes: a fraction rounds down to whole bytes |
| 2.9 | 2 bytes |
| empty text | fails, rather than decoding as zero |
| 1,5GiB, 1,024 | fails: a comma is neither a decimal point nor a thousands separator |
| -1MiB, +1MiB | fails: a size has no sign |
| 16 megabytes, MiB | fails: not a number followed by a known unit |
| 8EiB | fails: one byte past the largest 64-bit signed integer, while 7EiB decodes |

MB is 10^6 bytes and MiB is 2^20, so an operator who writes `1MB` meaning a mebibyte gets 1000000 bytes, about 4.6% less.

Through [config/configloader](../configloader), a number in the config file, such as `max_size: 1048576`, decodes as that many bytes, and text from the file or the environment decodes as above. A size that fails to decode fails the load with configloader's `ErrUndecodableValue`, naming the key and the type, never the text. An empty environment variable is unset, as it is for any key. A negative number in the file is a number rather than text, so it decodes, and a gte=0 tag on the field rejects it.

Validate tags compare the number of bytes, whatever form the operator wrote: a field tagged `validate:"lte=1048576"` set to `2MiB` fails validation under its key, and the violation reports the bound in bytes.

## Exported Members

| Name | Description |
|------|-------------|
| Bytes | A byte size, an int64 underneath. A number in a config file decodes as that many bytes, validate tags compare the byte count, and int64(b) converts it. |
| Bytes.UnmarshalText | Sets the size from text, by the rules in Configuration. Text that isn't a size fails with ErrInvalidSize and leaves the size unchanged. |
| KB | A kilobyte, 10^3 bytes. |
| MB | A megabyte, 10^6 bytes. |
| GB | A gigabyte, 10^9 bytes. |
| TB | A terabyte, 10^12 bytes. |
| KiB | A kibibyte, 2^10 bytes. |
| MiB | A mebibyte, 2^20 bytes. |
| GiB | A gibibyte, 2^30 bytes. |
| TiB | A tebibyte, 2^40 bytes. |
| ErrInvalidSize | Text that isn't a size: empty, not a number with a known unit, holding a comma or a sign, or larger than the largest int64. Quotes the text. |

## Usage

### Standalone

Decode a size from text with `UnmarshalText`, and write sizes in code with the unit constants:

```go
var limit configsize.Bytes

if err := limit.UnmarshalText([]byte("64MiB")); err != nil {
	return fmt.Errorf("parsing limit: %w", err)
}

fmt.Println(int64(limit))               // 67108864
fmt.Println(limit == 64*configsize.MiB) // true
```

### With fx

`configsize` has no Module: Bytes holds no state and needs no wiring. Declare the field as a Bytes, with its default and its validate tags in bytes, and load the Config through `configloader.Provide`:

```go
type Config struct {
	MaxSize configsize.Bytes `mapstructure:"max_size" validate:"gte=0,lte=1073741824"`
}

app := fx.New(
	configloader.Provide(configloader.Options[Config]{
		Name:     "my-svc",
		Defaults: Config{MaxSize: 64 * configsize.MiB},
	}),
	fx.Invoke(func(cfg Config) { /* int64(cfg.MaxSize) bytes */ }),
)
```

The operator writes the size with a unit, in the file:

```yaml
max_size: 256MiB
```

or in the environment, as `MY_SVC_MAX_SIZE=256MiB`. A number of bytes, such as `max_size: 268435456`, loads as it always did. A size over the `lte` bound, such as `2GiB`, fails validation under `max_size`.
