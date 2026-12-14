package protobuf_test

import (
	"encoding/json/v2"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

//go:generate sh -c "cd testdata && buf generate && mv gen/acme/llm/v1/messages.pb.go ../messages_test.go && mv gen/acme/llm/v1/legacy.pb.go ../legacy_test.go && rm -r gen && buf build --as-file-descriptor-set -o descriptors.binpb"

// comments parses testdata/descriptors.binpb, the descriptor set that kept its source info.
func comments(t *testing.T) *protoregistry.Files {
	t.Helper()

	raw, err := os.ReadFile("testdata/descriptors.binpb")
	require.NoError(t, err)

	var set descriptorpb.FileDescriptorSet
	require.NoError(t, proto.Unmarshal(raw, &set))

	files, err := protodesc.NewFiles(&set)
	require.NoError(t, err)

	return files
}

func marshal(t *testing.T, v any) string {
	t.Helper()

	raw, err := json.Marshal(v, json.Deterministic(true))
	require.NoError(t, err)

	return string(raw)
}
