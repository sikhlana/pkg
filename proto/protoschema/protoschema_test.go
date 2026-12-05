package protoschema_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/invopop/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/sourcecontextpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.saifmahmud.name/pkg/proto/protoschema"
)

type obj = map[string]any

var (
	plainString = obj{"type": "string"}
	plainInt32  = obj{"type": "integer", "format": "int32"}
	plainInt64  = obj{"type": "string", "format": "int64"}
	widenedU32  = obj{"type": "integer", "format": "int64"}
	address     = obj{"type": "object", "properties": obj{"street": plainString, "city": plainString}}
)

func TestMessage_NamesPropertiesByJSONNameInFieldOrder(t *testing.T) {
	s := protoschema.New(protoschema.Options{}).Message(descriptor(&Page{}))

	assert.Equal(t, []string{"pageUrl", "siteId"}, names(s))
}

func TestMessage_EmptyMessageIsAnObjectWithNoProperties(t *testing.T) {
	got := asJSON(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Empty{})))

	assert.Equal(t, obj{"type": "object"}, got)
}

func TestMessage_ScalarsTakeProtojsonTypes(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Scalars{})))

	assert.Equal(t, obj{
		"boolValue":     obj{"type": "boolean"},
		"stringValue":   plainString,
		"bytesValue":    obj{"type": "string", "format": "byte"},
		"int32Value":    plainInt32,
		"sint32Value":   plainInt32,
		"sfixed32Value": plainInt32,
		"uint32Value":   widenedU32,
		"fixed32Value":  widenedU32,
		"int64Value":    plainInt64,
		"sint64Value":   plainInt64,
		"sfixed64Value": plainInt64,
		"uint64Value":   plainInt64,
		"fixed64Value":  plainInt64,
		"floatValue":    obj{"type": "number", "format": "float"},
		"doubleValue":   obj{"type": "number", "format": "double"},
		"grade":         obj{"type": "string", "enum": []any{"GRADE_UNSPECIFIED", "GRADE_A", "GRADE_B"}},
	}, got)
}

func TestMessage_EnumListsZeroUnlessOmitted(t *testing.T) {
	wire := props(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Scalars{})))
	assert.Equal(t, []any{"GRADE_UNSPECIFIED", "GRADE_A", "GRADE_B"}, wire["grade"].(obj)["enum"])

	model := props(t, protoschema.New(protoschema.Options{OmitEnumZero: true}).Message(descriptor(&Scalars{})))
	assert.Equal(t, []any{"GRADE_A", "GRADE_B"}, model["grade"].(obj)["enum"])
}

func TestMessage_CollectionsNestTheirValuesAndOneofsAreOrdinary(t *testing.T) {
	got := object(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Collections{})))

	assert.Equal(t, obj{
		"type": "object",
		"properties": obj{
			"tags":   obj{"type": "array", "items": plainString},
			"counts": obj{"type": "object", "additionalProperties": plainInt32},
			"email":  plainString,
			"phone":  plainString,
		},
	}, got, "no required list: a oneof requires none of its members")
}

func TestMessage_WellKnownTypesTakeTheirProtojsonShape(t *testing.T) {
	s := protoschema.New(protoschema.Options{}).Message(descriptor(&WellKnown{}))
	got := props(t, s)

	assert.Equal(t, obj{
		"timestamp":   obj{"type": "string", "format": "date-time"},
		"duration":    plainString,
		"fieldMask":   plainString,
		"struct":      obj{"type": "object"},
		"value":       true,
		"listValue":   obj{"type": "array"},
		"any":         obj{"type": "object"},
		"empty":       obj{"type": "object"},
		"doubleValue": obj{"type": "number", "format": "double"},
		"floatValue":  obj{"type": "number", "format": "float"},
		"int64Value":  plainInt64,
		"uint64Value": plainInt64,
		"int32Value":  plainInt32,
		"uint32Value": widenedU32,
		"boolValue":   obj{"type": "boolean"},
		"stringValue": plainString,
		"bytesValue":  obj{"type": "string", "format": "byte"},
		"sourceContext": obj{
			"type": "object", "properties": obj{"fileName": plainString},
		},
		"nullValue":   obj{"type": "null"},
		"clear":       obj{"type": "null"},
		"replacement": plainString,
	}, got)

	value, ok := s.Properties.Get("value")
	require.True(t, ok)
	assert.Equal(t, &jsonschema.Schema{}, value, "Value holds any JSON: no type, no constraint")
}

func TestMessage_RequiredFollowsANarrowSetOfRules(t *testing.T) {
	got := object(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Required{})))

	assert.Equal(t, []any{"name", "nonEmpty", "nonEmptyList", "nonEmptyMap"}, got["required"],
		"optionalNonEmpty has presence, ignoredIfZero and ignoredAlways are ignored, and positive "+
			"and fixedLength reject zero through rules that don't count")
}

func TestMessage_CarriesStringAndIntegerRules(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Constraints{})))

	assert.Equal(t, obj{
		"slug": obj{
			"type": "string", "minLength": float64(1), "maxLength": float64(64), "pattern": "^[a-z]+$",
		},
		"labels":        obj{"type": "array", "items": obj{"type": "string", "maxLength": float64(10)}},
		"ignoredAlways": plainString,
		"ignoredIfZero": obj{"type": "string", "minLength": float64(1)},
		"exclusive":     obj{"type": "integer", "format": "int32", "minimum": float64(1), "maximum": float64(99)},
		"inclusive":     obj{"type": "integer", "format": "int32", "minimum": float64(5), "maximum": float64(20)},
		"outside":       plainInt32,
		"big":           obj{"type": "string", "format": "int64", "maximum": float64(10)},
		"count":         obj{"type": "integer", "format": "int64", "minimum": float64(1)},
		"ignoredBounds": plainInt32,
		"ignoredLabels": obj{"type": "array", "items": plainString},
	}, got)
}

func TestMessage_LeavesUnsupportedRulesOut(t *testing.T) {
	got := object(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Unsupported{})))

	assert.Equal(t, obj{
		"type": "object",
		"properties": obj{
			"first":         plainString,
			"second":        plainString,
			"bigUnsigned":   plainInt64,
			"signed32":      plainInt32,
			"signed64":      plainInt64,
			"fixed32Value":  widenedU32,
			"fixed64Value":  plainInt64,
			"sfixed32Value": plainInt32,
			"sfixed64Value": plainInt64,
			"ratio":         obj{"type": "number", "format": "float"},
			"score":         obj{"type": "number", "format": "double"},
			"exact":         plainString,
			"byteBounded":   plainString,
			"affixed":       plainString,
			"listed":        plainString,
			"unlisted":      plainString,
			"fixed":         plainString,
			"email":         plainString,
			"id":            plainString,
			"constant":      plainInt32,
			"choices":       plainInt32,
			"excluded":      plainInt64,
			"payload":       obj{"type": "string", "format": "byte"},
			"grade":         obj{"type": "string", "enum": []any{"GRADE_UNSPECIFIED", "GRADE_A", "GRADE_B"}},
			"boundedList":   obj{"type": "array", "items": plainString},
			"checkedMap":    obj{"type": "object", "additionalProperties": plainString},
			"checked":       plainString,
			"startsAt":      plainInt64,
			"endsAt":        plainInt64,
		},
	}, got)
}

func TestMessage_InlinesNestedMessagesAndEndsACycle(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Node{})))

	assert.Equal(t, obj{"type": "object"}, got["next"])

	site := props(t, protoschema.New(protoschema.Options{}).Message(descriptor(&Site{})))

	assert.Equal(t, address, site["address"])
	assert.Equal(t, obj{"type": "array", "items": address}, site["branches"])
}

func TestMessage_EmitsReferencesWithDefinitionsCollectedOnce(t *testing.T) {
	b := protoschema.New(protoschema.Options{RefPrefix: refPrefix})

	assert.Equal(t, obj{"$ref": refPrefix + "acme.v1.Site"}, asJSON(t, b.Message(descriptor(&Site{}))))
	assert.Equal(t, obj{"$ref": refPrefix + "acme.v1.Customer"}, asJSON(t, b.Message(descriptor(&Customer{}))))

	defs := b.Definitions()
	require.Len(t, defs, 3)

	addressRef := obj{"$ref": refPrefix + "acme.v1.Address"}
	site := props(t, defs["acme.v1.Site"])

	assert.Equal(t, addressRef, site["address"])
	assert.Equal(t, obj{"type": "array", "items": addressRef}, site["branches"])
	assert.Equal(t, addressRef, props(t, defs["acme.v1.Customer"])["home"])
	assert.Equal(t, address, asJSON(t, defs["acme.v1.Address"]))
}

func TestMessage_RecursiveMessageResolvesThroughItsReference(t *testing.T) {
	b := protoschema.New(protoschema.Options{RefPrefix: refPrefix})
	b.Message(descriptor(&Node{}))

	defs := b.Definitions()
	require.Len(t, defs, 1)
	assert.Equal(t, obj{"$ref": refPrefix + "acme.v1.Node"}, props(t, defs["acme.v1.Node"])["next"])
}

func TestMessage_ClosedClosesEveryMessageObject(t *testing.T) {
	site := object(t, protoschema.New(protoschema.Options{Closed: true}).Message(descriptor(&Site{})))
	siteProps := site["properties"].(obj)

	assert.Equal(t, false, site["additionalProperties"])
	assert.Equal(t, false, siteProps["address"].(obj)["additionalProperties"])
	assert.Equal(t, obj{"type": "object", "additionalProperties": plainString}, siteProps["labels"],
		"a map still accepts its values")

	b := protoschema.New(protoschema.Options{Closed: true, RefPrefix: refPrefix})
	b.Message(descriptor(&Site{}))

	for name, def := range b.Definitions() {
		assert.Equal(t, false, object(t, def)["additionalProperties"], name)
	}
}

func TestMessage_ClosedLeavesCyclesAndOpenObjectsOpen(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{Closed: true}).Message(descriptor(&Node{})))

	assert.Equal(t, obj{"type": "object"}, got["next"], "the inline cycle stands in for nested data")
	assert.Equal(t, obj{"type": "object"}, got["metadata"], "a Struct holds any object")
	assert.Equal(t, obj{"type": "object", "additionalProperties": plainString}, got["tags"])
}

func TestMessage_FieldCommentBecomesItsDescription(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{Comments: comments(t, false)}).Message(descriptor(&Site{})))

	assert.Equal(t, obj{"type": "string", "description": "The site's public hostname."}, got["host"])
}

func TestMessage_MessageCommentGoesOnItsDefinition(t *testing.T) {
	b := protoschema.New(protoschema.Options{RefPrefix: refPrefix, Comments: comments(t, false)})
	b.Message(descriptor(&Site{}))

	defs := b.Definitions()

	assert.Equal(t, "A postal address,\nas printed on an envelope.", defs["acme.v1.Address"].Description)
	assert.Equal(t, "A site an account publishes.", defs["acme.v1.Site"].Description)
}

func TestMessage_FieldCommentSitsBesideAReference(t *testing.T) {
	b := protoschema.New(protoschema.Options{RefPrefix: refPrefix, Comments: comments(t, false)})
	b.Message(descriptor(&Site{}))

	got := props(t, b.Definitions()["acme.v1.Site"])

	assert.Equal(t, obj{
		"$ref":        refPrefix + "acme.v1.Address",
		"description": "Where the site's owner receives post.",
	}, got["address"])
}

func TestMessage_InlinedMessageTakesOnlyItsFieldComment(t *testing.T) {
	s := protoschema.New(protoschema.Options{Comments: comments(t, false)}).Message(descriptor(&Site{}))
	got := props(t, s)

	assert.Equal(t, "A site an account publishes.", s.Description)
	assert.Equal(t, "Where the site's owner receives post.", got["address"].(obj)["description"])
	assert.Equal(t, address, got["billing"], "no field comment, and the message's isn't inlined")
}

func TestMessage_RepeatedFieldCommentGoesOnTheArray(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{Comments: comments(t, false)}).Message(descriptor(&Site{})))

	assert.Equal(t, obj{"type": "array", "description": "Every office the site lists.", "items": address},
		got["branches"])
}

func TestMessage_IgnoresOtherComments(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{Comments: comments(t, false)}).Message(descriptor(&Site{})))

	assert.Equal(t, plainString, got["trailing"], "a trailing comment")
	assert.Equal(t, plainString, got["detached"], "a detached comment")
	assert.Equal(t, obj{"type": "string", "enum": []any{"GRADE_UNSPECIFIED", "GRADE_A", "GRADE_B"}}, got["grade"],
		"an enum value's comment")
}

func TestMessage_NoCommentsWithoutAUsableSet(t *testing.T) {
	build := func(files *protoregistry.Files) []byte {
		b := protoschema.New(protoschema.Options{RefPrefix: refPrefix, Comments: files})
		root := b.Message(descriptor(&Site{}))

		raw, err := json.Marshal(obj{"root": root, "defs": b.Definitions()})
		require.NoError(t, err)

		return raw
	}

	want := build(nil)
	assert.NotContains(t, string(want), "description")

	for name, files := range map[string]*protoregistry.Files{
		"set without the message": new(protoregistry.Files),
		"set without source info": comments(t, true),
	} {
		assert.JSONEq(t, string(want), string(build(files)), name)
	}
}

func TestBuilder_SeparateBuildersRunConcurrently(t *testing.T) {
	files := comments(t, false)
	build := func() []byte {
		b := protoschema.New(protoschema.Options{RefPrefix: refPrefix, Closed: true, Comments: files})
		b.Message(descriptor(&Site{}))
		b.Message(descriptor(&Node{}))

		raw, err := json.Marshal(b.Definitions())
		assert.NoError(t, err)

		return raw
	}

	want := build()

	var wg sync.WaitGroup

	for range 2 {
		wg.Go(func() {
			for range 50 {
				assert.JSONEq(t, string(want), string(build()))
			}
		})
	}

	wg.Wait()
}

func TestMessage_WellKnownRootTakesItsProtojsonShape(t *testing.T) {
	for name, opts := range map[string]protoschema.Options{
		"inline":    {Closed: true},
		"reference": {Closed: true, RefPrefix: refPrefix},
	} {
		b := protoschema.New(opts)

		assert.Equal(t, obj{"type": "string", "format": "date-time"},
			asJSON(t, b.Message(descriptor(&timestamppb.Timestamp{}))), name)
		assert.Equal(t, obj{"type": "object"}, asJSON(t, b.Message(descriptor(&structpb.Struct{}))), name)
		assert.Empty(t, b.Definitions(), name)
	}
}

func TestMessage_NullValueIsNullEvenWithEnumZeroOmitted(t *testing.T) {
	got := props(t, protoschema.New(protoschema.Options{OmitEnumZero: true}).Message(descriptor(&WellKnown{})))

	assert.Equal(t, obj{"type": "null"}, got["nullValue"])
	assert.Equal(t, obj{"type": "null"}, got["clear"], "a oneof's clear member")
}

func TestMessage_OtherGoogleProtobufMessagesAreOrdinary(t *testing.T) {
	sourceContext := descriptor(&sourcecontextpb.SourceContext{})

	inline := object(t, protoschema.New(protoschema.Options{Closed: true}).Message(sourceContext))
	assert.Equal(t, obj{
		"type":                 "object",
		"properties":           obj{"fileName": plainString},
		"additionalProperties": false,
	}, inline)

	b := protoschema.New(protoschema.Options{RefPrefix: refPrefix})

	assert.Equal(t, obj{"$ref": refPrefix + "google.protobuf.SourceContext"}, asJSON(t, b.Message(sourceContext)))
	assert.Contains(t, b.Definitions(), "google.protobuf.SourceContext")

	b.Message(descriptor(&WellKnown{}))

	wellKnown := props(t, b.Definitions()["acme.v1.WellKnown"])
	assert.Equal(t, obj{"$ref": refPrefix + "google.protobuf.SourceContext"}, wellKnown["sourceContext"])
}

func TestMessage_EmptyIsAnOrdinaryMessage(t *testing.T) {
	closed := props(t, protoschema.New(protoschema.Options{Closed: true}).Message(descriptor(&WellKnown{})))
	assert.Equal(t, obj{"type": "object", "additionalProperties": false}, closed["empty"])

	root := asJSON(t, protoschema.New(protoschema.Options{Closed: true}).Message(descriptor(&emptypb.Empty{})))
	assert.Equal(t, obj{"type": "object", "additionalProperties": false}, root)

	b := protoschema.New(protoschema.Options{RefPrefix: refPrefix})
	b.Message(descriptor(&WellKnown{}))

	emptyRef := obj{"$ref": refPrefix + "google.protobuf.Empty"}
	assert.Equal(t, emptyRef, props(t, b.Definitions()["acme.v1.WellKnown"])["empty"])
	assert.Equal(t, obj{"type": "object"}, asJSON(t, b.Definitions()["google.protobuf.Empty"]))
	assert.Equal(t, emptyRef, asJSON(t, b.Message(descriptor(&emptypb.Empty{}))))
}
