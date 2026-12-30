package activitypub_user

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestOutboxRouter_Update confirms which handler each Update reaches. Every case is refused before it
// touches storage, so the root error's location names the code that ran.
func TestOutboxRouter_Update(t *testing.T) {

	// A zero Factory has an empty host, so this server's Object URLs start with "/@"
	userID := primitive.NewObjectID()
	objectURL := "/@" + userID.Hex() + "/pub/objects/" + primitive.NewObjectID().Hex()

	// test routes one Update and checks where it was refused
	test := func(name string, object map[string]any, to any, wantLocation string) {
		t.Run(name, func(t *testing.T) {

			context, _ := newResponseContext()
			context.factory = &service.Factory{}
			context.user = &model.User{UserID: userID}

			activity := streams.NewDocument(mapof.Any{
				vocab.PropertyType:   vocab.ActivityTypeUpdate,
				vocab.PropertyActor:  "/@" + userID.Hex(),
				vocab.PropertyTo:     to,
				vocab.PropertyObject: object,
			})

			err := outboxRouter.Handle(context, activity)
			require.Error(t, err)
			require.Equal(t, wantLocation, derp.Location(derp.Unwrap(err)), "unexpected error: %v", err)
		})
	}

	// An Update of an Object reaches UpdateAddressed whatever its type, and is refused there for being public
	const merged = "service.Object.UpdateAddressed"
	test("Note", map[string]any{vocab.PropertyID: objectURL, vocab.PropertyType: vocab.ObjectTypeNote}, vocab.NamespaceActivityStreamsPublic, merged)
	test("Article", map[string]any{vocab.PropertyID: objectURL, vocab.PropertyType: vocab.ObjectTypeArticle}, vocab.NamespaceActivityStreamsPublic, merged)
	test("no type", map[string]any{vocab.PropertyID: objectURL, vocab.PropertyContent: "Hello"}, vocab.NamespaceActivityStreamsPublic, merged)
	test("another type", map[string]any{vocab.PropertyID: objectURL, vocab.PropertyType: vocab.ActivityTypeQuestion}, vocab.NamespaceActivityStreamsPublic, merged)

	// Every other Update keeps the wildcard's behavior, and is refused there for naming no one
	const wildcard = "handler.activitypub_user.requireRecipients"
	test("Person", map[string]any{vocab.PropertyID: "/@" + userID.Hex(), vocab.PropertyType: vocab.ActorTypePerson}, nil, wildcard)
	test("no type, remote", map[string]any{vocab.PropertyID: "https://remote.example/notes/1", vocab.PropertyContent: "Hello"}, nil, wildcard)
	test("no type, no id", map[string]any{vocab.PropertyContent: "Hello"}, nil, wildcard)
	test("Collection", map[string]any{vocab.PropertyID: "/@" + userID.Hex() + "/pub/collections/" + primitive.NewObjectID().Hex(), vocab.PropertyType: "EmissaryContext"}, nil, wildcard)
}
