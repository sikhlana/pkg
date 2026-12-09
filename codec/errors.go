package codec

import "errors"

var (
	// ErrDuplicateMediaType is two codecs of equal order claiming overlapping media types. It carries the media type
	// and both codecs.
	ErrDuplicateMediaType = errors.New("duplicate media type")

	// ErrInvalidMediaType is a codec claiming a media type no content type could match: one that doesn't parse as
	// type/subtype, carries parameters, or has * as its type. It carries the claim and the codec.
	ErrInvalidMediaType = errors.New("invalid media type")

	// ErrTrailingData is a JSON body with more than whitespace after its value: a second value, a stray byte or an
	// unterminated tail. It carries the offset of the first byte after the value that isn't JSON whitespace, where
	// the stray data starts, never the body itself.
	ErrTrailingData = errors.New("trailing data after JSON value")
)
