package model

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestObject_GetJSONLD verifies that blind recipients are removed at every level, from a copy
func TestObject_GetJSONLD(t *testing.T) {

	object := NewObject()
	object.Value = mapof.Any{
		vocab.PropertyID:  "https://example.com/@me/pub/objects/1",
		vocab.PropertyTo:  []any{"https://example.com/@visible"},
		vocab.PropertyBTo: []any{"https://example.com/@secret"},
		vocab.PropertyBCC: "https://example.com/@secret",
		vocab.PropertyAttachment: []any{
			map[string]any{vocab.PropertyName: "photo", vocab.PropertyBCC: "https://example.com/@deeperSecret"},
		},
	}

	result := object.GetJSONLD()

	require.Equal(t, mapof.Any{
		vocab.PropertyID:         "https://example.com/@me/pub/objects/1",
		vocab.PropertyTo:         []any{"https://example.com/@visible"},
		vocab.PropertyAttachment: []any{map[string]any{vocab.PropertyName: "photo"}},
	}, result)

	// The stored value keeps them, because an Update is delivered to them too
	require.Contains(t, object.Value, vocab.PropertyBTo)
	require.Contains(t, object.Value, vocab.PropertyBCC)
}

// TestObject_GetJSONLD_Empty verifies that an Object with no value is an empty document
func TestObject_GetJSONLD_Empty(t *testing.T) {
	require.Empty(t, NewObject().GetJSONLD())
	require.NotNil(t, Object{}.GetJSONLD())
}
