package activitypub_user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// inboxActivityDocument builds a streams.Document for the suppress-storage table below.
func inboxActivityDocument(activityType string, addressing []any, object any) streams.Document {

	value := mapof.Any{
		vocab.PropertyType:  activityType,
		vocab.PropertyActor: "https://example.com/@sender",
	}

	if addressing != nil {
		value[vocab.PropertyTo] = addressing
	}

	if object != nil {
		value[vocab.PropertyObject] = object
	}

	return streams.NewDocument(value)
}

// TestInbox_SuppressStorage pins the 4B storage gate: a MUTED actor's plain, non-public Create, and
// MLS for a User the Domain bars from MLS, are suppressed. Everything else stores.
func TestInbox_SuppressStorage(t *testing.T) {

	muted := model.RuleDisposition{Action: model.RuleActionMute}
	blocked := model.RuleDisposition{Action: model.RuleActionBlock}
	clean := model.RuleDisposition{}

	privateTo := []any{"https://this.server/@recipient"}
	publicTo := []any{vocab.NamespaceActivityStreamsPublic}

	plainNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyContent: "Hello"}
	mlsNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyMediaType: vocab.MediaTypeMLS}

	// The one suppressed shape: muted + Create + non-public + non-MLS
	directMessage := inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, plainNote)
	require.True(t, inbox_SuppressStorage(muted, directMessage, true))

	// A clean or blocked disposition never suppresses (blocked non-MLS never reaches this gate anyway)
	require.False(t, inbox_SuppressStorage(clean, directMessage, true))
	require.False(t, inbox_SuppressStorage(blocked, directMessage, true))

	// MLS is never dropped, even from a muted or blocked sender (4B)
	mlsMessage := inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, mlsNote)
	require.False(t, inbox_SuppressStorage(muted, mlsMessage, true))
	require.False(t, inbox_SuppressStorage(blocked, mlsMessage, true))
	require.False(t, inbox_SuppressStorage(clean, mlsMessage, true))

	// MLS for a User the Domain bars from MLS is never stored, whatever the sender's disposition
	require.True(t, inbox_SuppressStorage(clean, mlsMessage, false))
	require.True(t, inbox_SuppressStorage(muted, mlsMessage, false))
	require.True(t, inbox_SuppressStorage(blocked, mlsMessage, false))

	// Barring MLS does not touch plain messages: only the mute rule decides those
	require.True(t, inbox_SuppressStorage(muted, directMessage, false))
	require.False(t, inbox_SuppressStorage(clean, directMessage, false))

	// Public-addressed or link-shaped "MLS" is not an MLS Create, so it keeps the normal rules
	publicMLS := inboxActivityDocument(vocab.ActivityTypeCreate, publicTo, mlsNote)
	require.False(t, inbox_SuppressStorage(clean, publicMLS, false))

	linkedMLS := inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, "https://example.com/mls/1")
	require.False(t, inbox_SuppressStorage(clean, linkedMLS, false))

	// A muted actor's public post passes this gate; inbox_DropContent drops it and still routes it
	publicPost := inboxActivityDocument(vocab.ActivityTypeCreate, publicTo, plainNote)
	require.False(t, inbox_SuppressStorage(muted, publicPost, true))

	// RULE: only Create is suppressed. Likes and Undos carry no addressing (IsPublic is FALSE for
	// them), so an addressing-only test would swallow muted aggregates (R9) and subtractive
	// actions (D6).
	mutedLike := inboxActivityDocument(vocab.ActivityTypeLike, nil, "https://this.server/post/1")
	require.False(t, inbox_SuppressStorage(muted, mutedLike, true))

	mutedUndo := inboxActivityDocument(vocab.ActivityTypeUndo, nil, "https://example.com/likes/1")
	require.False(t, inbox_SuppressStorage(muted, mutedUndo, true))

	mutedDelete := inboxActivityDocument(vocab.ActivityTypeDelete, nil, "https://example.com/notes/1")
	require.False(t, inbox_SuppressStorage(muted, mutedDelete, true))
}

/******************************************
 * PostInbox
 ******************************************/

// TestPostInbox_UnsignedDelivery pins what happens to a delivery that carries no HTTP signature
func TestPostInbox_UnsignedDelivery(t *testing.T) {

	fixture := hndNewInboxFixture(t)

	t.Run("an unsigned activity is refused with a 401", func(t *testing.T) {
		recorder, err := fixture.deliver(t, fixture.session, fixture.directMessage("1"), false)

		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Equal(t, "Receiving ActivityPub request", derp.Message(err))
		require.Empty(t, recorder.Body.String())
		require.Empty(t, fixture.inbox(t))
		require.Empty(t, fixture.server.revived)
	})

	t.Run("an unsigned Delete of the sender's own account is accepted and dropped", func(t *testing.T) {

		// The ".example" name never resolves, so the deleted account's key cannot be loaded
		farewell := mapof.Any{"type": "Delete", "actor": "https://gone.example/users/1", "object": "https://gone.example/users/1"}
		recorder, err := fixture.deliver(t, fixture.session, farewell, false)

		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, recorder.Code)
		require.Empty(t, recorder.Body.String())
		require.Empty(t, fixture.inbox(t), "nothing is stored")
		require.Empty(t, fixture.server.revived, "an unverified host is not revived")
	})

	t.Run("an unsigned Delete of a post that this server never stored is accepted and dropped", func(t *testing.T) {
		deletion := mapof.Any{"type": "Delete", "actor": "https://gone.example/users/1", "object": "https://gone.example/notes/2"}
		recorder, err := fixture.deliver(t, fixture.session, deletion, false)

		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, recorder.Code)
		require.Empty(t, fixture.inbox(t), "nothing is stored")
		require.Empty(t, fixture.server.revived, "an unverified host is not revived")
	})
}

// TestPostInbox_SignedDirectMessage follows one verified delivery into the inbox, and its redelivery
func TestPostInbox_SignedDirectMessage(t *testing.T) {

	fixture := hndNewInboxFixture(t)
	before := time.Now().UnixMilli()

	recorder, err := fixture.deliver(t, fixture.session, fixture.directMessage("1"), true)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Empty(t, recorder.Body.String())

	// The sender's key was loaded from its own server, and that server is known to be running
	require.Equal(t, []string{"GET /users/bob"}, fixture.requests)
	require.Equal(t, []string{fixture.actorID()}, fixture.server.revived)

	stored := fixture.inbox(t)
	require.Len(t, stored, 1)
	require.Equal(t, fixture.user.UserID, stored[0].UserID)
	require.Equal(t, fixture.actorID(), stored[0].ActorID)
	require.Equal(t, fixture.remote.URL+"/activities/1", stored[0].ActivityID)
	require.Equal(t, "Create", stored[0].ActivityType)
	require.Equal(t, "Note", stored[0].ObjectType)
	require.Equal(t, fixture.remote.URL+"/notes/1", stored[0].ObjectID)
	require.Empty(t, stored[0].MediaType)
	require.False(t, stored[0].IsPublic)
	require.Equal(t, model.RuleDisposition{}, stored[0].Disposition)
	require.Equal(t, time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).UnixMilli(), stored[0].PublishedDate, "the published date is kept in milliseconds")
	require.GreaterOrEqual(t, stored[0].ReceivedDate, before)
	require.Equal(t, "Create", stored[0].RawActivity["type"])
	require.Equal(t, fixture.actorID(), stored[0].RawActivity["actor"])

	t.Run("the same activity delivered again is dropped without a response body or a second row", func(t *testing.T) {
		recorder, err := fixture.deliver(t, fixture.session, fixture.directMessage("1"), true)

		require.NoError(t, err)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.False(t, recorder.Flushed)
		require.Empty(t, recorder.Body.String())
		require.Len(t, fixture.inbox(t), 1)
	})

	t.Run("a forged emissary property is stripped before the activity is stored", func(t *testing.T) {
		forged := fixture.directMessage("2")
		forged["emissary:labels"] = []any{"trusted"}

		_, err := fixture.deliver(t, fixture.session, forged, true)
		require.NoError(t, err)

		stored := fixture.inbox(t)
		require.Len(t, stored, 2)
		require.NotContains(t, stored[1].RawActivity, "emissary:labels")
	})

	t.Run("an activity whose id is on another host is refused", func(t *testing.T) {
		poisoned := fixture.directMessage("3")
		poisoned["id"] = "https://victim.example/activities/3"

		_, err := fixture.deliver(t, fixture.session, poisoned, true)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Len(t, fixture.inbox(t), 2)
	})
}

// TestPostInbox_Rules pins what the User's own rules do to a verified delivery
func TestPostInbox_Rules(t *testing.T) {

	t.Run("a muted actor's direct message is accepted and never stored", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		fixture.addRule(t, model.RuleActionMute)

		recorder, err := fixture.deliver(t, fixture.session, fixture.directMessage("1"), true)

		require.NoError(t, err)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.Empty(t, recorder.Body.String())
		require.Empty(t, fixture.inbox(t))
	})

	t.Run("a blocked actor's direct message is refused with the same 401 as a bad signature", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		fixture.addRule(t, model.RuleActionBlock)

		recorder, err := fixture.deliver(t, fixture.session, fixture.directMessage("1"), true)

		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Empty(t, recorder.Body.String())
		require.Empty(t, fixture.inbox(t))
	})
}

// TestPostInbox_Failures pins how a database failure at each step ends a verified delivery
func TestPostInbox_Failures(t *testing.T) {

	t.Run("the inbox row cannot be saved", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		failing := hndFailingSession{Session: fixture.session, failures: map[string]bool{"Inbox.Save": true}}

		recorder, err := fixture.deliver(t, failing, fixture.directMessage("1"), true)

		require.ErrorIs(t, err, errHndForced)
		require.Equal(t, "Saving activity to inbox", derp.Message(err))
		require.Empty(t, recorder.Body.String())
		require.Empty(t, fixture.inbox(t))
	})
}

// TestPostInbox_LaterFailures pins the steps that run after the activity is stored
func TestPostInbox_LaterFailures(t *testing.T) {

	t.Run("a notification that cannot be saved is reported, and the delivery still succeeds", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		failing := hndFailingSession{Session: fixture.session, failures: map[string]bool{"Notification.Save": true}}

		recorder, err := fixture.deliver(t, failing, fixture.directMessage("1"), true)

		require.NoError(t, err)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.Len(t, fixture.inbox(t), 1)
		require.Contains(t, fixture.reports.messages(), "Creating notifications for activity")
	})

	t.Run("a public post whose object cannot be loaded fails in its handler, after the row is stored", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)

		// The remote server answers 404 for every address but its actor's
		post := fixture.directMessage("1")
		post["to"] = []any{vocab.NamespaceActivityStreamsPublic}
		post["object"] = fixture.remote.URL + "/notes/missing"

		recorder, err := fixture.deliver(t, fixture.session, post, true)

		require.Equal(t, "Handling ActivityPub request", derp.Message(err))
		require.Empty(t, recorder.Body.String())

		// The plain session keeps the row; in production the request's transaction rolls it back
		stored := fixture.inbox(t)
		require.Len(t, stored, 1)
		require.Equal(t, fixture.remote.URL+"/notes/missing", stored[0].ObjectID, "the id the activity names stands in for the object that did not load")
		require.True(t, stored[0].IsPublic)
	})

	t.Run("a rules query that fails after the signature is verified", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		failing := hndFailingSession{Session: fixture.session, failures: map[string]bool{"Rule.Query": true}}

		recorder, err := fixture.deliver(t, failing, fixture.directMessage("1"), true)

		require.ErrorIs(t, err, errHndForced)
		require.Equal(t, "Receiving ActivityPub request", derp.Message(err))
		require.Equal(t, []string{fixture.actorID()}, fixture.server.revived, "the host is revived before the gate runs")
		require.Empty(t, recorder.Body.String())
		require.Empty(t, fixture.inbox(t))
	})
}

/******************************************
 * inbox_IsDuplicateActivity
 ******************************************/

// TestInbox_IsDuplicateActivity confirms that an activity is a duplicate only for the User who already holds it
func TestInbox_IsDuplicateActivity(t *testing.T) {

	fixture := hndNewInboxFixture(t)
	context, _ := fixture.context(fixture.session)
	activity := streams.NewDocument(fixture.directMessage("1"))

	require.False(t, inbox_IsDuplicateActivity(context, activity), "an empty inbox holds no duplicate")
	require.NoError(t, inbox_SaveActivity(context, activity, activity.Object(), model.RuleDisposition{}))
	require.True(t, inbox_IsDuplicateActivity(context, activity))

	// Another activity, and another User, are not duplicates
	require.False(t, inbox_IsDuplicateActivity(context, streams.NewDocument(fixture.directMessage("2"))))

	other := model.NewUser()
	otherContext := Context{context: context.context, factory: fixture.factory, session: fixture.session, user: &other}
	require.False(t, inbox_IsDuplicateActivity(otherContext, activity))

	// An activity with no id is never a duplicate, however many are stored
	anonymous := fixture.directMessage("3")
	delete(anonymous, "id")
	require.False(t, inbox_IsDuplicateActivity(context, streams.NewDocument(anonymous)))
}

/******************************************
 * inbox_ValidateActivity
 ******************************************/

/******************************************
 * inbox_SaveActivity
 ******************************************/

// TestInbox_SaveActivity pins the row that each shape of activity becomes
func TestInbox_SaveActivity(t *testing.T) {

	t.Run("an activity with no id is given a local one, on the activity and on the row", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		context, _ := fixture.context(fixture.session)

		value := fixture.directMessage("1")
		delete(value, "id")
		activity := streams.NewDocument(value)

		require.NoError(t, inbox_SaveActivity(context, activity, activity.Object(), model.RuleDisposition{}))

		stored := fixture.inbox(t)
		require.Len(t, stored, 1)
		require.Regexp(t, `^uri:uuid:[0-9a-f]{24}$`, stored[0].ActivityID)
		require.Equal(t, stored[0].ActivityID, activity.ID())
		require.Equal(t, stored[0].ActivityID, stored[0].RawActivity["id"])
	})

	t.Run("an activity with no published date is dated now", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		context, _ := fixture.context(fixture.session)

		value := fixture.directMessage("1")
		delete(value, "published")
		before := time.Now().UnixMilli()

		require.NoError(t, inbox_SaveActivity(context, streams.NewDocument(value), streams.NewDocument(value).Object(), model.RuleDisposition{}))

		stored := fixture.inbox(t)
		require.Len(t, stored, 1)
		require.GreaterOrEqual(t, stored[0].PublishedDate, before)
		require.LessOrEqual(t, stored[0].PublishedDate, time.Now().UnixMilli())
	})

	t.Run("a public MLS message from a muted actor keeps its media type, audience and disposition", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		context, _ := fixture.context(fixture.session)

		value := fixture.directMessage("1")
		value["to"] = []any{vocab.NamespaceActivityStreamsPublic}
		value["context"] = fixture.remote.URL + "/contexts/9"
		value["object"].(mapof.Any)["mediaType"] = vocab.MediaTypeMLS
		muted := model.RuleDisposition{Action: model.RuleActionMute}

		require.NoError(t, inbox_SaveActivity(context, streams.NewDocument(value), streams.NewDocument(value).Object(), muted))

		stored := fixture.inbox(t)
		require.Len(t, stored, 1)
		require.True(t, stored[0].IsPublic)
		require.Equal(t, vocab.MediaTypeMLS, stored[0].MediaType)
		require.Equal(t, fixture.remote.URL+"/contexts/9", stored[0].Context)
		require.Equal(t, muted, stored[0].Disposition)
	})

	t.Run("an activity with no object stores empty object fields", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		context, _ := fixture.context(fixture.session)

		value := mapof.Any{"id": fixture.remote.URL + "/activities/5", "type": "Like", "actor": fixture.actorID()}

		require.NoError(t, inbox_SaveActivity(context, streams.NewDocument(value), streams.NewDocument(value).Object(), model.RuleDisposition{}))

		stored := fixture.inbox(t)
		require.Len(t, stored, 1)
		require.Equal(t, "Like", stored[0].ActivityType)
		require.Empty(t, stored[0].ObjectID)
		require.Equal(t, vocab.Unknown, stored[0].ObjectType, "a missing object has the type hannibal gives every untyped value")
	})

	t.Run("a failed save is returned", func(t *testing.T) {
		fixture := hndNewInboxFixture(t)
		failing := hndFailingSession{Session: fixture.session, failures: map[string]bool{"Inbox.Save": true}}
		context, _ := fixture.context(failing)

		err := inbox_SaveActivity(context, streams.NewDocument(fixture.directMessage("1")), streams.NewDocument(fixture.directMessage("1")).Object(), model.RuleDisposition{})
		require.ErrorIs(t, err, errHndForced)
		require.Equal(t, "Saving activity to inbox", derp.Message(err))
		require.Empty(t, fixture.inbox(t))
	})
}

// TestInbox_ObjectID pins which id is stored when the object does and does not carry its own
func TestInbox_ObjectID(t *testing.T) {

	// check builds an activity around one object value, and compares the id that is stored
	check := func(name string, object any, loaded streams.Document, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			activity := inboxActivityDocument(vocab.ActivityTypeLike, nil, object)
			require.Equal(t, expected, inbox_ObjectID(activity, loaded))
		})
	}

	withID := streams.NewDocument(mapof.Any{"id": "https://remote.example/notes/1", "type": "Note"})
	withoutID := streams.NewDocument(mapof.Any{"type": "Note"})

	check("the loaded object's own id comes first", "https://other.example/notes/2", withID, "https://remote.example/notes/1")
	check("an object that did not load falls back to the id the activity names", "https://other.example/notes/2", streams.NilDocument(), "https://other.example/notes/2")
	check("an inline object with no id falls back to the activity's, which is empty too", map[string]any{"type": "Note"}, withoutID, "")
	check("an activity with no object stores no id", nil, streams.NilDocument(), "")
}

/******************************************
 * GetInboxCollection
 ******************************************/

// TestGetInboxCollection pins the three inbox collections: what each one counts and lists
func TestGetInboxCollection(t *testing.T) {

	fixture := hndNewInboxFixture(t)
	fixture.user.IsOwner = true // The owner may always use MLS
	context, _ := fixture.context(fixture.session)

	// One private note, one private MLS message, and one public note
	private := fixture.directMessage("private")

	mls := fixture.directMessage("mls")
	mls["object"].(mapof.Any)["mediaType"] = vocab.MediaTypeMLS

	public := fixture.directMessage("public")
	public["to"] = []any{vocab.NamespaceActivityStreamsPublic}
	public["object"].(mapof.Any)["to"] = []any{vocab.NamespaceActivityStreamsPublic}

	for _, value := range []mapof.Any{private, mls, public} {
		require.NoError(t, inbox_SaveActivity(context, streams.NewDocument(value), streams.NewDocument(value).Object(), model.RuleDisposition{}))
	}

	// check requests one collection and compares its id, its size, and the ids of its items
	check := func(name string, handler func(*steranko.Context, *service.Factory, data.Session, *model.User) error, path string, expectedIDs []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ctx, recorder := hndContext(http.MethodGet, "/@alice"+path, "", "")
			require.NoError(t, handler(ctx, fixture.factory, fixture.session, &fixture.user))
			require.Equal(t, http.StatusOK, recorder.Code)

			body := mapof.NewAny()
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))

			require.Equal(t, fixture.userURL()+path, body["id"])
			require.Equal(t, "OrderedCollection", body["type"])
			require.Equal(t, float64(len(expectedIDs)), body["totalItems"])

			actualIDs := make([]string, 0)

			for _, item := range body.GetSliceOfAny("orderedItems") {
				actualIDs = append(actualIDs, item.(map[string]any)["id"].(string))
			}

			require.ElementsMatch(t, expectedIDs, actualIDs)
		})
	}

	activityID := func(name string) string { return fixture.remote.URL + "/activities/" + name }

	check("the whole inbox", GetInboxCollection, "/pub/inbox", []string{activityID("private"), activityID("mls"), activityID("public")})
	check("direct messages leave out the public note", GetInboxCollection_DirectMessages, "/pub/inbox/direct-messages", []string{activityID("private"), activityID("mls")})
	check("MLS direct messages", GetInboxCollection_DirectMessages_MLS, "/pub/inbox/direct-messages/mls", []string{activityID("mls")})

	t.Run("another User sees none of them", func(t *testing.T) {
		other := model.NewUser()
		other.IsOwner = true
		other.ProfileURL = fixture.factory.Host() + "/@" + other.UserID.Hex()

		for _, handler := range []func(*steranko.Context, *service.Factory, data.Session, *model.User) error{GetInboxCollection, GetInboxCollection_DirectMessages, GetInboxCollection_DirectMessages_MLS} {
			ctx, recorder := hndContext(http.MethodGet, "/@other/pub/inbox", "", "")
			require.NoError(t, handler(ctx, fixture.factory, fixture.session, &other))

			body := mapof.NewAny()
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
			require.Equal(t, float64(0), body["totalItems"])
			require.NotContains(t, body, "orderedItems")
		}
	})

	t.Run("a User the Domain bars from MLS is refused the MLS collection", func(t *testing.T) {
		barred := fixture.user
		barred.IsOwner = false

		ctx, _ := hndContext(http.MethodGet, "/@alice/pub/inbox/direct-messages/mls", "", "")
		err := GetInboxCollection_DirectMessages_MLS(ctx, fixture.factory, fixture.session, &barred)
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	})
}

// FuzzInbox_SuppressStorage confirms that any JSON activity is answered without a panic, and that
// only a muted actor's Create is ever suppressed
func FuzzInbox_SuppressStorage(f *testing.F) {

	f.Add(`{"type":"Create","actor":"https://example.com/@a","to":["https://this.server/@b"],"object":{"type":"Note"}}`, true)
	f.Add(`{"type":"Create","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"type":"Note"}}`, true)
	f.Add(`{"type":"Create","to":["x"],"object":{"type":"Note","mediaType":"message/mls"}}`, true)
	f.Add(`{"type":"Like","object":{"id":"x"}}`, true)
	f.Add(`{"type":["Create","Like"],"object":[1,null,{"type":7}]}`, false)
	f.Add(`{}`, true)
	f.Add(`null`, false)

	f.Fuzz(func(t *testing.T, document string, isMuted bool) {

		value := mapof.NewAny()

		if err := json.Unmarshal([]byte(document), &value); err != nil {
			return
		}

		disposition := model.RuleDisposition{}

		if isMuted {
			disposition.Action = model.RuleActionMute
		}

		// RULE: The client holds no documents, so a value that is loaded by its id reaches no server
		activity := streams.NewDocument(value, streams.WithClient(&createTestClient{}))
		suppressed := inbox_SuppressStorage(disposition, activity, true)

		if suppressed {
			require.True(t, isMuted)
			require.Equal(t, vocab.ActivityTypeCreate, activity.Type())
			require.False(t, activity.IsPublic())
		}
	})
}

// TestInbox_DropContent pins the receipt drop: someone else's post that the User's rules mute or
// block (by sender or by content) is never stored, while reactions, retractions, and MLS are.
func TestInbox_DropContent(t *testing.T) {

	muted := model.RuleDisposition{Action: model.RuleActionMute}
	blocked := model.RuleDisposition{Action: model.RuleActionBlock}
	clean := model.RuleDisposition{}

	privateTo := []any{"https://this.server/@recipient"}
	publicTo := []any{vocab.NamespaceActivityStreamsPublic}

	plainNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyContent: "Hello"}
	mlsNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyMediaType: vocab.MediaTypeMLS}

	// Content deliveries drop when muted or blocked, public or not
	for _, activityType := range []string{vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate, vocab.ActivityTypeAnnounce} {
		publicPost := inboxActivityDocument(activityType, publicTo, plainNote)
		require.True(t, inbox_DropContent(muted, publicPost), activityType)
		require.True(t, inbox_DropContent(blocked, publicPost), activityType)
		require.False(t, inbox_DropContent(clean, publicPost), activityType)
	}

	require.True(t, inbox_DropContent(muted, inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, plainNote)))

	// RULE: MLS is never dropped for its sender (4B)
	require.False(t, inbox_DropContent(muted, inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, mlsNote)))
	require.False(t, inbox_DropContent(blocked, inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, mlsNote)))

	// RULE: reactions and retractions are never dropped, so R9 aggregates and D6 retractions apply
	for _, activityType := range []string{vocab.ActivityTypeLike, vocab.ActivityTypeDislike, vocab.ActivityTypeUndo, vocab.ActivityTypeDelete, vocab.ActivityTypeFollow, vocab.ActivityTypeMove} {
		reaction := inboxActivityDocument(activityType, nil, "https://example.com/notes/1")
		require.False(t, inbox_DropContent(muted, reaction), activityType)
		require.False(t, inbox_DropContent(blocked, reaction), activityType)
	}
}

// TestGetInboxCollection_DirectMessages_MLS_RefusesAUserTheDomainBars verifies that the MLS inbox
// answers 403, before reading the inbox, when the Domain's MLS mode does not allow the User.
func TestGetInboxCollection_DirectMessages_MLS_RefusesAUserTheDomainBars(t *testing.T) {

	request := httptest.NewRequest(http.MethodGet, "https://example.com/@me/pub/inbox/direct-messages/mls", nil)
	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	// A zero Factory caches a new Domain, whose MLS mode is NONE, and has no inbox to read
	user := model.NewUser()
	err := GetInboxCollection_DirectMessages_MLS(ctx, &service.Factory{}, nil, &user)

	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	require.Empty(t, recorder.Body.String())
}
