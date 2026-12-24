package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_Update_CopiesIsSubscribable keeps IsSubscribable in step with the TemplateID that Update copies
func TestStream_Update_CopiesIsSubscribable(t *testing.T) {

	source := NewStream()
	source.TemplateID = "paid-article"
	source.IsSubscribable = true

	target := NewStream()
	target.Update(source)
	require.True(t, target.IsSubscribable)

	// An Update to a free Template clears it again
	target.Update(NewStream())
	require.False(t, target.IsSubscribable)
}

// TestStream_Update_LeavesLocationAndMove pins two of the fields Update leaves alone by design
func TestStream_Update_LeavesLocationAndMove(t *testing.T) {

	target := NewStream()
	target.Location.Name = "Kept"
	target.MovedTo = primitive.NewObjectID().Hex()

	target.Update(NewStream())
	require.Equal(t, "Kept", target.Location.Name)
	require.NotEmpty(t, target.MovedTo)
}
