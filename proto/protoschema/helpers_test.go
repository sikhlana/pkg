package protoschema_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/invopop/jsonschema"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

//go:generate sh -c "cd testdata && buf generate && mv gen/acme/v1/messages.pb.go ../messages_test.go && rm -r gen && buf build --as-file-descriptor-set -o descriptors.binpb"

const refPrefix = "#/components/schemas/"

// descriptor returns the descriptor of a generated message.
func descriptor(m proto.Message) protoreflect.MessageDescriptor {
	return m.ProtoReflect().Descriptor()
}

// comments parses testdata/descriptors.binpb, dropping its source info when stripped is true.
func comments(t *testing.T, stripped bool) *protoregistry.Files {
	t.Helper()

	raw, err := os.ReadFile("testdata/descriptors.binpb")
	require.NoError(t, err)

	var set descriptorpb.FileDescriptorSet
	require.NoError(t, proto.Unmarshal(raw, &set))

	if stripped {
		for _, file := range set.GetFile() {
			file.SourceCodeInfo = nil
		}
	}

	files, err := protodesc.NewFiles(&set)
	require.NoError(t, err)

	return files
}

// asJSON marshals a schema and decodes it into generic JSON values.
func asJSON(t *testing.T, s *jsonschema.Schema) any {
	t.Helper()

	raw, err := json.Marshal(s)
	require.NoError(t, err)

	var out any
	require.NoError(t, json.Unmarshal(raw, &out))

	return out
}

// object marshals a schema that must be a JSON object.
func object(t *testing.T, s *jsonschema.Schema) map[string]any {
	t.Helper()

	out, ok := asJSON(t, s).(map[string]any)
	require.True(t, ok, "want a JSON object")

	return out
}

// props returns the decoded properties of an object schema.
func props(t *testing.T, s *jsonschema.Schema) map[string]any {
	t.Helper()

	out, ok := object(t, s)["properties"].(map[string]any)
	require.True(t, ok, "want properties")

	return out
}

// names returns an object schema's property names in order.
func names(s *jsonschema.Schema) []string {
	var out []string

	for pair := s.Properties.Oldest(); pair != nil; pair = pair.Next() {
		out = append(out, pair.Key)
	}

	return out
}
