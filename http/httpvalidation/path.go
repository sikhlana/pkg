package httpvalidation

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Path is a field's full path from the validated value, one [Segment] per step: a field's name, a list index or a map
// key. It encodes as a JSON array of strings and non-negative integers, the shape of a Standard Schema issue path, so
// each client builds its own key from it (items.1.qty, items[1].qty).
type Path []Segment

// ParsePath reads path text in dot syntax (items.0.qty), bracket syntax (items[0].qty) or a mix. Dots split segments
// outside brackets, and a bracket holds one segment, its dots included (labels[app.kubernetes.io/name]). A segment
// that is a canonical decimal fitting an int, with no sign and no leading zero but 0 itself, is an index; any other,
// 007 included, is a name. Text with an empty segment, or an unclosed or stray bracket, fails with an error matching
// [ErrInvalidPath] that carries the text.
func ParsePath(s string) (Path, error) {
	var path Path

	rest, bracket := s, strings.HasPrefix(s, "[")

	for {
		var seg string

		if bracket {
			end := strings.IndexAny(rest[1:], "[]") + 1

			if end <= 1 || rest[end] != ']' {
				return nil, fmt.Errorf("%w: %q", ErrInvalidPath, s)
			}

			seg, rest = rest[1:end], rest[end+1:]
		} else {
			end := strings.IndexAny(rest, ".[]")

			if end < 0 {
				end = len(rest)
			}

			if end == 0 {
				return nil, fmt.Errorf("%w: %q", ErrInvalidPath, s)
			}

			seg, rest = rest[:end], rest[end:]
		}

		path = append(path, parseSegment(seg))

		switch {
		case rest == "":
			return path, nil
		case rest[0] == '.':
			rest, bracket = rest[1:], false
		case rest[0] == '[':
			bracket = true
		default:
			return nil, fmt.Errorf("%w: %q", ErrInvalidPath, s)
		}
	}
}

// String renders the path with dots, such as items.1.qty, for logs and test messages. It isn't a wire format: a name
// holding a dot reads as two segments.
func (p Path) String() string {
	var b strings.Builder

	for i, s := range p {
		if i > 0 {
			b.WriteByte('.')
		}

		b.WriteString(s.String())
	}

	return b.String()
}

// Segment is one step of a [Path]: a name or an index, never both. [NameSegment] and [IndexSegment] build one; the zero
// Segment is the name "".
type Segment struct {
	name    string
	index   int
	isIndex bool
}

// NameSegment returns a segment naming a field by its binding name, a proto field by its JSON name, a oneof by its
// name, or a map key by its text, whatever the key's type.
func NameSegment(name string) Segment {
	return Segment{name: name}
}

// IndexSegment returns a segment for a list or array index. It panics on a negative index, which no JSON path can
// hold.
func IndexSegment(index int) Segment {
	if index < 0 {
		panic(fmt.Sprintf("httpvalidation: IndexSegment: negative index %d", index))
	}

	return Segment{index: index, isIndex: true}
}

// Name returns the segment's name, reporting false when it's an index.
func (s Segment) Name() (string, bool) {
	return s.name, !s.isIndex
}

// Index returns the segment's index, reporting false when it's a name.
func (s Segment) Index() (int, bool) {
	return s.index, s.isIndex
}

// String returns the segment's name, or its index in decimal.
func (s Segment) String() string {
	if s.isIndex {
		return strconv.Itoa(s.index)
	}

	return s.name
}

// MarshalJSON encodes a name as a JSON string and an index as a JSON number.
func (s Segment) MarshalJSON() ([]byte, error) {
	if s.isIndex {
		return strconv.AppendInt(nil, int64(s.index), 10), nil
	}

	return json.Marshal(s.name)
}

// UnmarshalJSON decodes a JSON string as a name and a non-negative JSON integer that fits an int as an index.
// Anything else, such as a bool, null, a negative or fractional number, or an integer past an int's range, fails with
// an error matching [ErrInvalidPath].
func (s *Segment) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var name string

		if err := json.Unmarshal(b, &name); err != nil {
			return err
		}

		*s = NameSegment(name)

		return nil
	}

	if i, ok := index(string(b)); ok {
		*s = IndexSegment(i)

		return nil
	}

	return fmt.Errorf("%w: segment %s", ErrInvalidPath, b)
}

// parseSegment reads one segment of path text: an index when it's a canonical decimal fitting an int, and a name
// otherwise.
func parseSegment(s string) Segment {
	if i, ok := index(s); ok {
		return IndexSegment(i)
	}

	return NameSegment(s)
}

// index reads s as a canonical decimal fitting an int: digits only, with no leading zero but 0 itself.
func index(s string) (int, bool) {
	if s == "" || s[0] < '0' || s[0] > '9' || (s[0] == '0' && s != "0") {
		return 0, false
	}

	i, err := strconv.Atoi(s)

	return i, err == nil
}

// compareSegments orders an index before a name, indices numerically and names by their bytes.
func compareSegments(a, b Segment) int {
	switch {
	case a.isIndex && b.isIndex:
		return cmp.Compare(a.index, b.index)
	case a.isIndex:
		return -1
	case b.isIndex:
		return 1
	default:
		return strings.Compare(a.name, b.name)
	}
}
