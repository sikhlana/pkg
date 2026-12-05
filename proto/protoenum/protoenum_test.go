package protoenum_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/descriptorpb"

	"go.saifmahmud.name/pkg/proto/protoenum"
)

// descriptorpb.FeatureSet_FieldPresence is a real generated enum, so the tests need no protos of
// their own.
type presence = descriptorpb.FeatureSet_FieldPresence

const (
	zeroName = "FIELD_PRESENCE_UNKNOWN"
	explicit = "EXPLICIT"
	implicit = "IMPLICIT"
	legacy   = "LEGACY_REQUIRED"
)

// explicitOrImplicit admits EXPLICIT and IMPLICIT only, as an exhaustive switch.
func explicitOrImplicit(value presence) bool {
	switch value {
	case descriptorpb.FeatureSet_EXPLICIT, descriptorpb.FeatureSet_IMPLICIT:
		return true
	case descriptorpb.FeatureSet_FIELD_PRESENCE_UNKNOWN, descriptorpb.FeatureSet_LEGACY_REQUIRED:
		return false
	default:
		return false
	}
}

func TestProject_KeepsEnumOrderAndWithholdsTheZeroValue(t *testing.T) {
	vocabulary := protoenum.Project[presence]()

	assert.Equal(t, []string{explicit, implicit, legacy}, vocabulary.Values())

	got, ok := vocabulary.Lookup(zeroName)
	assert.False(t, ok)
	assert.Equal(t, descriptorpb.FeatureSet_FIELD_PRESENCE_UNKNOWN, got)
}

func TestProject_IncludesTheZeroValueOnRequest(t *testing.T) {
	vocabulary := protoenum.Project(protoenum.IncludingZero[presence]())

	assert.Equal(t, []string{zeroName, explicit, implicit, legacy}, vocabulary.Values())

	got, ok := vocabulary.Lookup(zeroName)
	assert.True(t, ok)
	assert.Equal(t, descriptorpb.FeatureSet_FIELD_PRESENCE_UNKNOWN, got)
}

func TestProject_HonoursACallerSuppliedRule(t *testing.T) {
	vocabulary := protoenum.Project(protoenum.Permitting(explicitOrImplicit))

	assert.Equal(t, []string{explicit, implicit}, vocabulary.Values())

	_, ok := vocabulary.Lookup(legacy)
	assert.False(t, ok)
}

func TestProject_LastOptionWins(t *testing.T) {
	onlyExplicit := func(value presence) bool { return value == descriptorpb.FeatureSet_EXPLICIT }

	vocabulary := protoenum.Project(protoenum.IncludingZero[presence](), protoenum.Permitting(onlyExplicit))

	assert.Equal(t, []string{explicit}, vocabulary.Values())
}

func TestLookup_ResolvesEveryProjectedName(t *testing.T) {
	vocabulary := protoenum.Project[presence]()

	for name, want := range map[string]presence{
		explicit: descriptorpb.FeatureSet_EXPLICIT,
		implicit: descriptorpb.FeatureSet_IMPLICIT,
		legacy:   descriptorpb.FeatureSet_LEGACY_REQUIRED,
	} {
		got, ok := vocabulary.Lookup(name)
		assert.True(t, ok, name)
		assert.Equal(t, want, got, name)
	}
}

func TestLookup_FailsClosedOutsideTheVocabulary(t *testing.T) {
	vocabulary := protoenum.Project[presence]()

	for _, name := range []string{"", zeroName, "explicit", "FIELD_PRESENCE_BANANA"} {
		got, ok := vocabulary.Lookup(name)
		assert.False(t, ok, name)
		assert.Equal(t, descriptorpb.FeatureSet_FIELD_PRESENCE_UNKNOWN, got, name)
	}
}

func TestValues_ReturnsACopy(t *testing.T) {
	vocabulary := protoenum.Project[presence]()

	listed := vocabulary.Values()
	listed[0] = "CHANGED"

	assert.Equal(t, []string{explicit, implicit, legacy}, vocabulary.Values())
}

func TestVocabulary_IsSafeForConcurrentReads(t *testing.T) {
	vocabulary := protoenum.Project[presence]()

	var wg sync.WaitGroup

	for range 8 {
		wg.Go(func() {
			assert.Equal(t, []string{explicit, implicit, legacy}, vocabulary.Values())

			got, ok := vocabulary.Lookup(implicit)
			assert.True(t, ok)
			assert.Equal(t, descriptorpb.FeatureSet_IMPLICIT, got)
		})
	}

	wg.Wait()
}

func TestNames_ReturnsEveryValueInEnumOrder(t *testing.T) {
	descriptor := descriptorpb.FeatureSet_FIELD_PRESENCE_UNKNOWN.Descriptor()

	assert.Equal(t, []string{zeroName, explicit, implicit, legacy}, protoenum.Names(descriptor))
}

func TestValues_IsEmptyNotNilWhenNothingIsAdmitted(t *testing.T) {
	vocabulary := protoenum.Project(protoenum.Permitting(func(presence) bool { return false }))

	raw, err := json.Marshal(vocabulary.Values())
	require.NoError(t, err)
	assert.JSONEq(t, `[]`, string(raw))
}
