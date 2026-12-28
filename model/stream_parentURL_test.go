package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_ParentURL names the parent on this Stream's own origin, and nothing when there is no parent or host
func TestStream_ParentURL(t *testing.T) {

	parentID := primitive.NewObjectID()
	grandparentID := primitive.NewObjectID()

	child := NewStream()
	child.URL = "https://example.com:8443/abc?x=1#frag"
	child.ParentID = parentID
	child.ParentIDs = []primitive.ObjectID{grandparentID, parentID}

	require.Equal(t, "https://example.com:8443/"+parentID.Hex(), child.ParentURL())
	require.Equal(t, "https://example.com:8443/"+grandparentID.Hex(), child.GrandparentURL())

	// A top-level Stream has no parent
	top := NewStream()
	top.URL = "https://example.com/abc"
	require.Empty(t, top.ParentURL())
	require.Empty(t, top.GrandparentURL())

	// An opaque URL has no host to serve the parent
	opaque := NewStream()
	opaque.URL = "urn:uuid:1234"
	opaque.ParentID = parentID
	require.Empty(t, opaque.ParentURL())
}
