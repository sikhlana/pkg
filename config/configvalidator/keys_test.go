package configvalidator_test

import (
	"log/slog"
	"net"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/config/configvalidator"
)

type Base struct {
	Name string
}

// pointerText decodes itself from text through a pointer receiver only, as time.Time does.
type pointerText struct {
	value string
}

func (p *pointerText) UnmarshalText(text []byte) error {
	p.value = string(text)

	return nil
}

func TestKeySegment(t *testing.T) {
	tests := []struct {
		name  string
		field reflect.StructField
		want  string
		ok    bool
	}{
		{
			name:  "tagged",
			field: reflect.StructField{Name: "ReadTimeout", Tag: `mapstructure:"read_timeout"`},
			want:  "read_timeout",
			ok:    true,
		},
		{name: "untagged", field: reflect.StructField{Name: "Port"}, want: "Port", ok: true},
		{
			name:  "options ignored",
			field: reflect.StructField{Name: "Port", Tag: `mapstructure:"port,omitempty" validate:"required"`},
			want:  "port",
			ok:    true,
		},
		{
			name:  "squashed",
			field: reflect.StructField{Name: "Base", Anonymous: true, Tag: `mapstructure:",squash"`},
			want:  "",
			ok:    true,
		},
		{
			name:  "squashed with a name",
			field: reflect.StructField{Name: "Base", Tag: `mapstructure:"base,omitempty,squash"`},
			want:  "",
			ok:    true,
		},
		{
			name:  "embedded without squash",
			field: reflect.StructField{Name: "Base", Anonymous: true},
			want:  "Base",
			ok:    true,
		},
		{name: "skipped", field: reflect.StructField{Name: "Secret", Tag: `mapstructure:"-"`}, want: "", ok: false},
		{
			name:  "unexported",
			field: reflect.StructField{Name: "secret", PkgPath: "example.com/app", Tag: `mapstructure:"secret"`},
			want:  "",
			ok:    false,
		},
		{
			name: "unexported embedded with squash",
			field: reflect.StructField{
				Name: "base", PkgPath: "example.com/app", Anonymous: true, Tag: `mapstructure:",squash"`,
			},
			want: "",
			ok:   true,
		},
		{
			name:  "unexported embedded without squash",
			field: reflect.StructField{Name: "base", PkgPath: "example.com/app", Anonymous: true},
			want:  "",
			ok:    false,
		},
		{
			name:  "unexported squash without embedding",
			field: reflect.StructField{Name: "base", PkgPath: "example.com/app", Tag: `mapstructure:",squash"`},
			want:  "",
			ok:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := configvalidator.KeySegment(tt.field)

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDecodesText(t *testing.T) {
	tests := []struct {
		name string
		typ  reflect.Type
		want bool
	}{
		{name: "time.Time", typ: reflect.TypeFor[time.Time](), want: true},
		{name: "netip.Prefix", typ: reflect.TypeFor[netip.Prefix](), want: true},
		{name: "slog.Level", typ: reflect.TypeFor[slog.Level](), want: true},
		{name: "net.IP", typ: reflect.TypeFor[net.IP](), want: true},
		{name: "pointer receiver", typ: reflect.TypeFor[pointerText](), want: true},
		{name: "pointer to a text type", typ: reflect.TypeFor[*time.Time](), want: true},
		{name: "plain struct", typ: reflect.TypeFor[Base](), want: false},
		{name: "string", typ: reflect.TypeFor[string](), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, configvalidator.DecodesText(tt.typ))
		})
	}
}

func TestHasTagOption(t *testing.T) {
	tests := []struct {
		name   string
		tag    reflect.StructTag
		option string
		want   bool
	}{
		{name: "the only option", tag: `mapstructure:",remain"`, option: "remain", want: true},
		{name: "among others", tag: `mapstructure:"base,omitempty,squash"`, option: "squash", want: true},
		{name: "absent", tag: `mapstructure:"base,omitempty"`, option: "squash", want: false},
		{name: "the name, not an option", tag: `mapstructure:"squash"`, option: "squash", want: false},
		{name: "no tag", option: "squash", want: false},
		{name: "another tag's option", tag: `json:",squash"`, option: "squash", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field := reflect.StructField{Name: "Base", Tag: tt.tag}

			assert.Equal(t, tt.want, configvalidator.HasTagOption(field, tt.option))
		})
	}
}

// displayed has a String method written for display, which an entry's name must not use.
type displayed int

func (d displayed) String() string {
	return "display"
}

func TestEntryName(t *testing.T) {
	hidden := struct{ level slog.Level }{level: slog.LevelWarn}

	tests := []struct {
		name string
		key  reflect.Value
		want string
	}{
		{name: "string", key: reflect.ValueOf("eu-west"), want: "eu-west"},
		{name: "bool", key: reflect.ValueOf(true), want: "true"},
		{name: "int", key: reflect.ValueOf(-3), want: "-3"},
		{name: "uint", key: reflect.ValueOf(uint8(7)), want: "7"},
		{name: "float", key: reflect.ValueOf(1.5), want: "1.5"},
		{name: "text form", key: reflect.ValueOf(slog.LevelWarn), want: "WARN"},
		{name: "display ignored", key: reflect.ValueOf(displayed(2)), want: "2"},
		{name: "through an interface", key: reflect.ValueOf(map[any]int{"a": 1}).MapKeys()[0], want: "a"},
		{name: "the zero Value", key: reflect.Value{}, want: ""},
		{name: "through an unexported field", key: reflect.ValueOf(hidden).Field(0), want: "4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, configvalidator.EntryName(tt.key))
		})
	}
}
