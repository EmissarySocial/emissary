package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestUser_DeleteImages_AttachmentGone clears an avatar or header whose attachment no longer exists
func TestUser_DeleteImages_AttachmentGone(t *testing.T) {

	attachmentService := NewAttachment()
	service := NewUser()
	service.attachmentService = &attachmentService

	// brokenSession finds no attachment, then fails to save the User
	session := brokenSession{}

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()
	user.IconID = primitive.NewObjectID()
	user.ImageID = primitive.NewObjectID()

	err := service.DeleteAvatar(session, &user, "test")
	require.False(t, derp.IsNotFound(err), "a missing attachment does not stop the delete")
	require.True(t, user.IconID.IsZero(), "the avatar reference is cleared")

	err = service.DeleteImage(session, &user, "test")
	require.False(t, derp.IsNotFound(err), "a missing attachment does not stop the delete")
	require.True(t, user.ImageID.IsZero(), "the header reference is cleared")
}
