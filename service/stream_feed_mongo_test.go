package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data/option"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_QueryPublicOutbox stores Streams at several depths and audiences, and confirms that
// the feed holds only what the User sent to followers and anyone may view
func TestStream_QueryPublicOutbox(t *testing.T) {

	database := newStreamTokenDatabase(t)
	service := newStreamTokenService()
	session := newStreamTokenSession(t, database)

	ownerID := primitive.NewObjectID()
	collectionID := primitive.NewObjectID()
	circleID := primitive.NewObjectID()

	// add stores one public, published Stream under the User, after the edit is applied
	add := func(label string, createDate int64, edit func(*model.Stream)) {
		stream := model.NewStream()
		stream.TemplateID = "outbox-message"
		stream.ParentID = ownerID
		stream.ParentIDs = []primitive.ObjectID{ownerID}
		stream.Label = label
		stream.AttributedTo.UserID = ownerID
		stream.DefaultAllow = model.NewAnonymousPermissions()
		stream.IsOutbox.Set(true)
		stream.CreateDate = createDate
		edit(&stream)
		require.NoError(t, session.Collection("Stream").Save(&stream, "test"))
	}

	nothing := func(*model.Stream) {}

	// A Note on the profile
	add("note", 100, nothing)

	// An Article inside a collection, one level below the profile
	add("article", 300, func(stream *model.Stream) {
		stream.TemplateID = "qwerty-article"
		stream.ParentID = collectionID
		stream.ParentIDs = []primitive.ObjectID{ownerID, collectionID}
	})

	// A Photo inside a collection, shared with anonymous visitors and a Circle
	add("photo", 200, func(stream *model.Stream) {
		stream.TemplateID = "qwerty-photo"
		stream.ParentID = collectionID
		stream.ParentIDs = []primitive.ObjectID{ownerID, collectionID}
		stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous, circleID}
	})

	// The collection itself, which is never sent to followers
	add("collection", 400, func(stream *model.Stream) {
		stream.TemplateID = "qwerty-collection"
		stream.IsOutbox.Set(false)
	})

	// A draft, which only its author may view
	add("draft", 500, func(stream *model.Stream) {
		stream.TemplateID = "qwerty-article"
		stream.ParentID = collectionID
		stream.ParentIDs = []primitive.ObjectID{ownerID, collectionID}
		stream.IsOutbox.Set(false)
		stream.DefaultAllow = model.Permissions{ownerID}
	})

	// Sent to followers, and shown only to a Circle
	add("members-only", 600, func(stream *model.Stream) {
		stream.DefaultAllow = model.Permissions{circleID}
	})

	// Sent to followers, and shown only to signed-in visitors
	add("signed-in", 700, func(stream *model.Stream) {
		stream.DefaultAllow = model.NewAuthenticatedPermissions()
	})

	// Deleted
	add("deleted", 800, func(stream *model.Stream) {
		stream.DeleteDate = 1
	})

	// Another User's public post
	add("stranger", 900, func(stream *model.Stream) {
		stream.AttributedTo.UserID = primitive.NewObjectID()
	})

	t.Run("lists public posts at every depth, newest first", func(t *testing.T) {
		streams, err := service.QueryPublicOutbox(session, ownerID)
		require.NoError(t, err)
		require.Equal(t, []string{"article", "photo", "note"}, streamLabels(streams))
	})

	t.Run("honors a row limit", func(t *testing.T) {
		streams, err := service.QueryPublicOutbox(session, ownerID, option.MaxRows(2))
		require.NoError(t, err)
		require.Equal(t, []string{"article", "photo"}, streamLabels(streams))
	})

	t.Run("a User with no posts gets an empty list", func(t *testing.T) {
		streams, err := service.QueryPublicOutbox(session, primitive.NewObjectID())
		require.NoError(t, err)
		require.Empty(t, streams)
	})
}
