package activitypub_user

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// hndOutboxFixture is one local User on example.com, with a throwaway database behind the session
type hndOutboxFixture struct {
	context  Context
	recorder *httptest.ResponseRecorder
	database *mongo.Database
	user     *model.User
}

// hndNewOutboxFixture returns a handler Context for a new User, whose response is recorded
func hndNewOutboxFixture(t *testing.T) hndOutboxFixture {

	t.Helper()

	session, database := hndNewSession(t)
	return hndNewOutboxFixtureOn(t, session, database)
}

// hndNewOutboxFixtureOn returns a handler Context for a new User on the provided session
func hndNewOutboxFixtureOn(t *testing.T, session data.Session, database *mongo.Database) hndOutboxFixture {

	t.Helper()

	factory := hndNewFactory(t, "example.com")
	user := model.NewUser()
	user.Username = "alice"

	ctx, recorder := hndContext(http.MethodPost, "/@alice/pub/outbox", "", "")

	return hndOutboxFixture{
		context:  Context{context: ctx, factory: factory, session: session, user: &user},
		recorder: recorder,
		database: database,
		user:     &user,
	}
}

// actorURL returns the address that the fixture's User sends activities as
func (fixture hndOutboxFixture) actorURL() string {
	return "https://example.com/@" + fixture.user.UserID.Hex()
}

// count returns the number of records in one collection
func (fixture hndOutboxFixture) count(t *testing.T, collection string) int64 {

	t.Helper()

	count, err := fixture.database.Collection(collection).CountDocuments(context.Background(), bson.M{})
	require.NoError(t, err)

	return count
}

// article returns a Create of an Article from the fixture's User to one remote reader
func (fixture hndOutboxFixture) article() mapof.Any {

	const reader = "https://remote.example/@bob"

	return mapof.Any{
		vocab.PropertyID:    "urn:uuid:client-chosen-activity",
		vocab.PropertyType:  vocab.ActivityTypeCreate,
		vocab.PropertyActor: fixture.actorURL(),
		vocab.PropertyTo:    []any{reader},
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyID:      "urn:uuid:client-chosen-object",
			vocab.PropertyType:    vocab.ObjectTypeArticle,
			vocab.PropertyName:    "A Title",
			vocab.PropertyContent: "Hello",
			vocab.PropertyTo:      []any{reader},
		},
	}
}

// TestOutboxCreateArticle_Publishes confirms that an addressed Article is stored, queued, and named in the response
func TestOutboxCreateArticle_Publishes(t *testing.T) {

	fixture := hndNewOutboxFixture(t)
	activity := streams.NewDocument(fixture.article())

	require.NoError(t, outbox_CreateArticle(fixture.context, activity))
	require.Equal(t, http.StatusCreated, fixture.recorder.Code)
	require.Empty(t, fixture.recorder.Body.String())

	// The server chose both addresses, and each is under the User's own actor
	objectURL := fixture.recorder.Header().Get("Location")
	activityURL := fixture.recorder.Header().Get("X-Activity-Id")

	require.Regexp(t, `^`+fixture.actorURL()+`/pub/objects/[0-9a-f]{24}$`, objectURL)
	require.Regexp(t, `^`+fixture.actorURL()+`/pub/outbox/[0-9a-f]{24}$`, activityURL)
	require.Equal(t, objectURL, fixture.recorder.Header().Get("X-Object-Id"))

	// The activity handed in now carries the object's new id, in place of the client's
	require.Equal(t, objectURL, activity.Object().ID())

	// One Object and one OutboxItem are stored
	object := model.NewObject()
	require.NoError(t, fixture.database.Collection("Object").FindOne(context.Background(), bson.M{}).Decode(&object))
	require.Equal(t, fixture.user.UserID, object.UserID)
	require.Equal(t, objectURL, object.Value[vocab.PropertyID])
	require.Equal(t, "A Title", object.Value[vocab.PropertyName])
	require.Equal(t, []string{"https://remote.example/@bob"}, []string(object.Permissions))

	item := model.NewOutboxItem()
	require.NoError(t, fixture.database.Collection("OutboxItem").FindOne(context.Background(), bson.M{}).Decode(&item))
	require.Equal(t, activityURL, item.URL)
	require.Equal(t, fixture.user.UserID, item.ActorID)
	require.Equal(t, vocab.ActivityTypeCreate, item.ActivityType)
	require.Equal(t, objectURL, item.ObjectID)

	require.Equal(t, int64(1), fixture.count(t, "Object"))
	require.Equal(t, int64(1), fixture.count(t, "OutboxItem"))
}

// TestOutboxCreateArticle_Refusals pins each activity that is refused, and what it leaves behind
func TestOutboxCreateArticle_Refusals(t *testing.T) {

	t.Run("a public Article is not implemented, and stores nothing", func(t *testing.T) {
		fixture := hndNewOutboxFixture(t)
		value := fixture.article()
		value[vocab.PropertyTo] = []any{vocab.NamespaceActivityStreamsPublic}

		err := outbox_CreateArticle(fixture.context, streams.NewDocument(value))

		require.Equal(t, http.StatusNotImplemented, derp.ErrorCode(err))
		require.Equal(t, "Creating addressed object", derp.Message(err))
		require.False(t, fixture.context.context.Response().Committed)
		require.Empty(t, fixture.recorder.Header().Get("X-Activity-Id"))
		require.Zero(t, fixture.count(t, "Object"))
		require.Zero(t, fixture.count(t, "OutboxItem"))
	})

	t.Run("an Article sent as another actor is forbidden, after its Object was saved", func(t *testing.T) {
		fixture := hndNewOutboxFixture(t)
		value := fixture.article()
		value[vocab.PropertyActor] = "https://example.com/@" + model.NewUser().UserID.Hex()

		err := outbox_CreateArticle(fixture.context, streams.NewDocument(value))

		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "Creating addressed object", derp.Message(err))
		require.Empty(t, fixture.recorder.Header().Get("Location"))
		require.Zero(t, fixture.count(t, "OutboxItem"))

		// The plain session keeps the Object; in production the request's transaction rolls it back
		require.Equal(t, int64(1), fixture.count(t, "Object"))
	})

	t.Run("an Article whose actor is on another server is refused", func(t *testing.T) {
		fixture := hndNewOutboxFixture(t)
		value := fixture.article()
		value[vocab.PropertyActor] = "https://remote.example/@mallory"

		err := outbox_CreateArticle(fixture.context, streams.NewDocument(value))

		require.Error(t, err)
		require.Equal(t, "Creating addressed object", derp.Message(err))
		require.Zero(t, fixture.count(t, "OutboxItem"))
	})

	t.Run("an Object that cannot be saved is returned", func(t *testing.T) {
		session, database := hndNewSession(t)
		failing := hndFailingSession{Session: session, failures: map[string]bool{"Object.Save": true}}
		fixture := hndNewOutboxFixtureOn(t, failing, database)

		err := outbox_CreateArticle(fixture.context, streams.NewDocument(fixture.article()))

		require.ErrorIs(t, err, errHndForced)
		require.Equal(t, "Creating addressed object", derp.Message(err))
		require.False(t, fixture.context.context.Response().Committed)
		require.Zero(t, fixture.count(t, "Object"))
	})
}

// TestOutboxCreateArticle_IsRegistered confirms that the router sends a Create of an Article to this handler
func TestOutboxCreateArticle_IsRegistered(t *testing.T) {

	fixture := hndNewOutboxFixture(t)

	require.NoError(t, outboxRouter.Handle(fixture.context, streams.NewDocument(fixture.article())))
	require.Equal(t, http.StatusCreated, fixture.recorder.Code)
	require.NotEmpty(t, fixture.recorder.Header().Get("X-Object-Id"), "only the Create handler names an object")
	require.Equal(t, int64(1), fixture.count(t, "Object"))
}
