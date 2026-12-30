package activitypub_user

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPostInbox_NeighborCannotReplaceAnIdentity confirms that a signed activity never replaces the
// cached key of another account on the sender's own server, whatever shape carries the new key.
func TestPostInbox_NeighborCannotReplaceAnIdentity(t *testing.T) {

	forgedKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	test := func(name string, build func(bobID string, carolID string, key mapof.Any) mapof.Any) {
		t.Run(name, func(t *testing.T) {

			fixture := hndNewInboxFixture(t)
			carolID := fixture.remote.URL + "/users/carol"
			keyID := carolID + "#main-key"
			genuinePEM := cacheTestSeedActor(t, fixture, carolID)

			// Bob signs an activity that carries his own key under Carol's name
			activity := build(fixture.actorID(), carolID, mapof.Any{
				vocab.PropertyID:           keyID,
				vocab.PropertyOwner:        carolID,
				vocab.PropertyPublicKeyPEM: sigs.EncodePublicPEM(forgedKey),
			})
			activity[vocab.PropertyActor] = fixture.actorID()

			_, err := fixture.deliver(t, fixture.session, activity, true)
			require.NoError(t, err)

			// Carol's key is still her own, and no copy was made for the recipient
			key, err := fixture.factory.ActivityStream().PublicKeyFinder(keyID)
			require.NoError(t, err)
			require.Equal(t, genuinePEM, key.PEM)
			require.Equal(t, []primitive.ObjectID{primitive.NilObjectID}, cacheTestOwners(t, fixture, carolID))

			// A direct message signed with the forged key is refused
			message := fixture.directMessage("forged")
			message[vocab.PropertyActor] = carolID
			message.GetMap(vocab.PropertyObject)[vocab.PropertyAttributedTo] = carolID

			body, err := json.Marshal(message)
			require.NoError(t, err)

			request := httptest.NewRequest(http.MethodPost, fixture.factory.Host()+"/@alice/pub/inbox", strings.NewReader(string(body)))
			request.Header.Set(echo.HeaderContentType, "application/activity+json")
			require.NoError(t, sigs.Sign(request, keyID, forgedKey))

			ctx := &steranko.Context{Context: echo.New().NewContext(request, httptest.NewRecorder())}
			err = PostInbox(ctx, fixture.factory, fixture.session, &fixture.user)

			require.True(t, derp.IsUnauthorized(err), "want Unauthorized, got %v", err)

			for _, stored := range fixture.inbox(t) {
				require.NotEqual(t, carolID, stored.ActorID)
			}
		})
	}

	// create returns a Create for Bob's followers, whose object has Carol's address
	create := func(bobID string, carolID string, properties mapof.Any) mapof.Any {
		object := mapof.Any{vocab.PropertyID: carolID}

		for name, value := range properties {
			object[name] = value
		}

		return mapof.Any{
			vocab.PropertyID:     bobID + "/activities/1",
			vocab.PropertyType:   vocab.ActivityTypeCreate,
			vocab.PropertyTo:     []any{bobID + "/followers"},
			vocab.PropertyObject: object,
		}
	}

	test("an inline actor", func(bobID string, carolID string, key mapof.Any) mapof.Any {
		return create(bobID, carolID, mapof.Any{vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyInbox: bobID + "/inbox", vocab.PropertyPublicKey: key})
	})

	test("an inline actor that names Bob as its author", func(bobID string, carolID string, key mapof.Any) mapof.Any {
		return create(bobID, carolID, mapof.Any{vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyAttributedTo: bobID, vocab.PropertyPublicKey: key})
	})

	test("an inline actor addressed to a stranger", func(bobID string, carolID string, key mapof.Any) mapof.Any {
		result := create(bobID, carolID, mapof.Any{vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyPublicKey: key})
		result[vocab.PropertyTo] = []any{"https://elsewhere.social/@dan"}
		return result
	})

	test("Bob's own note with a key", func(bobID string, carolID string, key mapof.Any) mapof.Any {
		return create(bobID, carolID, mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyAttributedTo: bobID, vocab.PropertyPublicKey: key})
	})

	test("Bob's own note with a key among its tags", func(bobID string, carolID string, key mapof.Any) mapof.Any {
		return create(bobID, carolID, mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyAttributedTo: bobID, vocab.PropertyTag: []any{key}})
	})

	test("a Like with a key", func(bobID string, carolID string, key mapof.Any) mapof.Any {
		return mapof.Any{
			vocab.PropertyID:        carolID,
			vocab.PropertyType:      vocab.ActivityTypeLike,
			vocab.PropertyTo:        []any{bobID + "/followers"},
			vocab.PropertyObject:    bobID + "/notes/missing",
			vocab.PropertyPublicKey: key,
		}
	})
}

// TestPostInbox_PrivatePostIsKeptForItsRecipient confirms that a followers-only post is cached for
// the User who received it and for no one else, whether or not that User follows its author.
func TestPostInbox_PrivatePostIsKeptForItsRecipient(t *testing.T) {

	test := func(name string, isFollowed bool, wantNewsItems int64) {
		t.Run(name, func(t *testing.T) {

			fixture := hndNewInboxFixture(t)

			if isFollowed {
				following := model.NewFollowing()
				following.UserID = fixture.user.UserID
				following.URL = fixture.actorID()
				following.ProfileURL = fixture.actorID()
				following.Method = model.FollowingMethodActivityPub

				_, err := fixture.database.Collection("Following").InsertOne(context.Background(), following)
				require.NoError(t, err)
			}

			activity := cacheTestFollowersPost(fixture, fixture.actorID())
			noteID := activity.GetMap(vocab.PropertyObject).GetString(vocab.PropertyID)

			_, err := fixture.deliver(t, fixture.session, activity, true)
			require.NoError(t, err)
			require.Equal(t, []primitive.ObjectID{fixture.user.UserID}, cacheTestOwners(t, fixture, noteID))

			// The recipient reads it without a fetch
			loaded, err := fixture.factory.ActivityStream().UserClient(fixture.user.UserID).Load(noteID, ascache.WithCacheOnly())
			require.NoError(t, err)
			require.Equal(t, "Hello", loaded.Content())

			// Another User, and the server itself, do not
			_, err = fixture.factory.ActivityStream().UserClient(primitive.NewObjectID()).Load(noteID, ascache.WithCacheOnly())
			require.True(t, derp.IsNotFound(err))

			_, err = fixture.factory.ActivityStream().AppClient().Load(noteID, ascache.WithCacheOnly())
			require.True(t, derp.IsNotFound(err))

			// Only a followed author reaches the newsfeed
			count, err := fixture.database.Collection("NewsFeed").CountDocuments(context.Background(), bson.M{"userId": fixture.user.UserID})
			require.NoError(t, err)
			require.Equal(t, wantNewsItems, count)
		})
	}

	test("from someone the User follows", true, 1)
	test("from someone the User does not follow", false, 0)
}

// TestPostInbox_UnownedPostIsNotCached confirms that an inline post is accepted, and not cached,
// when its first author is not the actor that signed it.
func TestPostInbox_UnownedPostIsNotCached(t *testing.T) {

	test := func(name string, attributedTo func(bobID string) any) {
		t.Run(name, func(t *testing.T) {

			fixture := hndNewInboxFixture(t)
			activity := cacheTestFollowersPost(fixture, attributedTo(fixture.actorID()))

			_, err := fixture.deliver(t, fixture.session, activity, true)
			require.NoError(t, err)
			require.Empty(t, cacheTestOwners(t, fixture, activity.GetMap(vocab.PropertyObject).GetString(vocab.PropertyID)))
		})
	}

	test("no author", func(string) any { return nil })
	test("another server's author first", func(bobID string) any { return []any{"https://victim.social/@dana", bobID} })
}

// TestPostInbox_ActorUpdateIsReloaded confirms that an actor's Update of itself replaces the cached
// copy with the one its own server answers with, and not with the copy in the Update.
func TestPostInbox_ActorUpdateIsReloaded(t *testing.T) {

	fixture := hndNewInboxFixture(t)

	// The first delivery caches the actor as its server describes it
	_, err := fixture.deliver(t, fixture.session, fixture.directMessage("first"), true)
	require.NoError(t, err)

	_, err = fixture.deliver(t, fixture.session, mapof.Any{
		vocab.PropertyID:    fixture.actorID() + "/activities/update",
		vocab.PropertyType:  vocab.ActivityTypeUpdate,
		vocab.PropertyActor: fixture.actorID(),
		vocab.PropertyTo:    []any{fixture.actorID() + "/followers"},
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyID:    fixture.actorID(),
			vocab.PropertyType:  vocab.ActorTypePerson,
			vocab.PropertyName:  "Inline name",
			vocab.PropertyInbox: fixture.actorID() + "/inbox",
		},
	}, true)
	require.NoError(t, err)

	// Two requests for the actor: one for the first key lookup, and one for the Update
	fixture.mutex.Lock()
	require.Equal(t, []string{"GET /users/bob", "GET /users/bob"}, fixture.requests)
	fixture.mutex.Unlock()

	loaded, err := fixture.factory.ActivityStream().AppClient().Load(fixture.actorID(), ascache.WithCacheOnly())
	require.NoError(t, err)
	require.Empty(t, loaded.Name(), "the inline copy is not trusted")
	require.Equal(t, []primitive.ObjectID{primitive.NilObjectID}, cacheTestOwners(t, fixture, fixture.actorID()))
}

// cacheTestSeedActor caches an actor for everyone, as a fetch would, and returns its public key
func cacheTestSeedActor(t *testing.T, fixture *hndInboxFixture, actorID string) string {

	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	pem := sigs.EncodePublicPEM(privateKey)

	require.NoError(t, fixture.factory.ActivityStream().Save(streams.NewDocument(mapof.Any{
		vocab.PropertyID:    actorID,
		vocab.PropertyType:  vocab.ActorTypePerson,
		vocab.PropertyInbox: actorID + "/inbox",
		vocab.PropertyPublicKey: mapof.Any{
			vocab.PropertyID:           actorID + "#main-key",
			vocab.PropertyOwner:        actorID,
			vocab.PropertyPublicKeyPEM: pem,
		},
	})))

	return pem
}

// cacheTestFollowersPost returns a Create of a Note from the remote actor to its own followers
func cacheTestFollowersPost(fixture *hndInboxFixture, attributedTo any) mapof.Any {

	followers := []any{fixture.actorID() + "/followers"}

	result := fixture.directMessage("followers-only")
	result[vocab.PropertyTo] = followers

	object := result.GetMap(vocab.PropertyObject)
	object[vocab.PropertyTo] = followers
	object[vocab.PropertyAttributedTo] = attributedTo
	result[vocab.PropertyObject] = object

	return result
}

// cacheTestOwners returns the owner of every cached copy of a URL. A zero ID is the copy for everyone.
func cacheTestOwners(t *testing.T, fixture *hndInboxFixture, url string) []primitive.ObjectID {

	t.Helper()

	cursor, err := fixture.database.Collection("Document").Find(context.Background(), bson.M{"urls": url})
	require.NoError(t, err)

	rows := make([]struct {
		ActorID primitive.ObjectID `bson:"actorId"`
	}, 0)
	require.NoError(t, cursor.All(context.Background(), &rows))

	result := make([]primitive.ObjectID, 0, len(rows))

	for _, row := range rows {
		result = append(result, row.ActorID)
	}

	return result
}
