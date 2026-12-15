// Package configsize provides [Bytes], a config field type for a byte size that the operator writes as a number of
// bytes or as text with an SI or IEC unit, such as 64MiB or 64MB.
//
// SI units are powers of 1000 (MB is 10^6 bytes) and IEC units powers of 1024 (MiB is 2^20 bytes). [Bytes] is an
// int64 underneath, so validate tags compare it as a byte count, whatever form the operator wrote it in.
package configsize

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dustin/go-humanize"
)

// Bytes is a byte size. It decodes from text with an SI or IEC unit, or from a number of bytes; a number in a config
// file decodes as that many bytes without passing through text. Convert it with int64(b).
type Bytes int64

// Unit sizes, for defaults and code that builds configs: 64 * [MiB].
const (
	// KB is a kilobyte, 10^3 bytes.
	KB Bytes = 1000
	// MB is a megabyte, 10^6 bytes.
	MB = 1000 * KB
	// GB is a gigabyte, 10^9 bytes.
	GB = 1000 * MB
	// TB is a terabyte, 10^12 bytes.
	TB = 1000 * GB

	// KiB is a kibibyte, 2^10 bytes.
	KiB Bytes = 1 << 10
	// MiB is a mebibyte, 2^20 bytes.
	MiB = 1024 * KiB
	// GiB is a gibibyte, 2^30 bytes.
	GiB = 1024 * MiB
	// TiB is a tebibyte, 2^40 bytes.
	TiB = 1024 * GiB
)

// ErrInvalidSize reports text that isn't a size: empty, not a number with a known unit, holding a comma or a sign, or
// larger than the largest int64. The error quotes the text.
var ErrInvalidSize = errors.New("invalid size")

// UnmarshalText sets b from text: a decimal number, then optionally a space and a unit. KB, MB, GB, TB, PB and EB are
// powers of 1000, KiB, MiB, GiB, TiB, PiB and EiB powers of 1024; units match ignoring case, and the trailing B may
// be left out (64Mi, 64k). A number without a unit is bytes, and a fraction rounds down to whole bytes. Text that
// isn't a size fails with [ErrInvalidSize], leaving b unchanged.
func (b *Bytes) UnmarshalText(text []byte) error {
	s := string(text)

	// go-humanize drops commas as thousands separators, so a decimal comma would load 1,5GiB as 15 GiB.
	if strings.ContainsRune(s, ',') {
		return fmt.Errorf("%w: %q", ErrInvalidSize, s)
	}

	// ParseBigBytes multiplies exactly, where ParseBytes takes a fraction through float64 and can land a byte short.
	n, err := humanize.ParseBigBytes(s)
	if err != nil {
		return fmt.Errorf("%w: %q", ErrInvalidSize, s)
	}

	if !n.IsInt64() {
		return fmt.Errorf("%w: %q", ErrInvalidSize, s)
	}

	*b = Bytes(n.Int64())

	return nil
}
