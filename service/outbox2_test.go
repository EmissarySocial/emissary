package service

import (
	"context"
	"encoding/json"
	"iter"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/EmissarySocial/hannibal/delivery"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestOutbox2_Send pins the record-less send contract (PROFILE-UPDATE-FEDERATION.md D-1):
// an activity without an actor is rejected (the send consumer signs with the actor's key,
// so an actor-less activity could never deliver), while a well-formed activity is accepted.
// The mock session carries no queue and no transaction spool, so "accepted" here means the
// postcommit gate ran without error; actual delivery is covered by the federation matrix.
func TestOutbox2_Send(t *testing.T) {

	service := Outbox2{}

	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	// RULE: An activity without an actor is rejected
	missingActor := mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeUpdate,
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://example.com/@alice"},
	}

	require.Error(t, service.Send(session, missingActor))

	// A well-formed activity is accepted
	activity := mapof.Any{
		vocab.PropertyID:     "https://example.com/@alice#updates/cafebabe",
		vocab.PropertyType:   vocab.ActivityTypeUpdate,
		vocab.PropertyActor:  "https://example.com/@alice",
		vocab.PropertyCC:     []any{"https://example.com/@alice/pub/followers"},
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://example.com/@alice"},
	}

	require.NoError(t, service.Send(session, activity))
}

// newOutbox2PublishTest returns an Outbox2 on example.com and a mock session that spools every task it publishes
func newOutbox2PublishTest(t *testing.T) (*Outbox2, data.Session, *postcommit.Tasks) {

	t.Helper()

	locator := Locator{host: "https://example.com"}
	outbox2 := Outbox2{locator: &locator, host: "https://example.com", inboxService: &Inbox{}}
	spool := postcommit.NewTasks()

	session, err := mockdb.New().Session(postcommit.WithContext(context.Background(), spool))
	require.NoError(t, err)

	return &outbox2, session, spool
}

// countOutbox2 returns the number of rows in the OutboxItem collection
func countOutbox2(t *testing.T, session data.Session) int64 {

	t.Helper()

	count, err := session.Collection("OutboxItem").Count(exp.All())
	require.NoError(t, err)
	return count
}

// TestOutbox2_Save_StoresOnly verifies that Save writes the row and queues no delivery
func TestOutbox2_Save_StoresOnly(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)

	item := model.NewOutboxItem()
	item.ActorType = model.ActorTypeUser
	item.ActorID = primitive.NewObjectID()
	item.Activity = mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate,
		vocab.PropertyTo:   []any{"https://remote.example/@bob"},
	}

	require.NoError(t, outbox2.Save(session, &item, "test"))
	require.Equal(t, int64(1), countOutbox2(t, session))
	require.Empty(t, spool.Drain(), "Save must never deliver; an import stores history through it")
}

// TestOutbox2_Publish_MintsAndQueues verifies that Publish mints the activity's URL, records what
// the activity is about, and queues one delivery task that names the stored row
func TestOutbox2_Publish_MintsAndQueues(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)
	userID := primitive.NewObjectID()
	permissions := model.Permissions{primitive.NewObjectID()}

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeCreate,
		vocab.PropertyActor:  "https://example.com/@" + userID.Hex(),
		vocab.PropertyTo:     []any{"https://remote.example/@bob"},
		vocab.PropertyBCC:    []any{"https://remote.example/@carol"},
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://example.com/notes/1", vocab.PropertyType: vocab.ObjectTypeNote},
	})

	activityURL, err := outbox2.Publish(session, model.ActorTypeUser, userID, activity, permissions)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(activityURL, "https://example.com/@"+userID.Hex()+"/pub/outbox/"), activityURL)
	require.Equal(t, activityURL, activity.ID(), "the caller's activity carries the minted id")

	// The row describes the activity
	item := model.NewOutboxItem()
	require.NoError(t, session.Collection("OutboxItem").Load(exp.Equal("url", activityURL), &item))
	require.Equal(t, model.ActorTypeUser, item.ActorType)
	require.Equal(t, userID, item.ActorID)
	require.Equal(t, vocab.ActivityTypeCreate, item.ActivityType)
	require.Equal(t, "https://example.com/notes/1", item.ObjectID)
	require.Equal(t, permissions, item.Permissions)
	require.ElementsMatch(t, []string{"https://remote.example/@bob", "https://remote.example/@carol"}, []string(item.Recipients))
	require.Equal(t, activityURL, item.Activity.GetString(vocab.PropertyID))

	// One task fans it out, after the commit, and carries the activity with its blind recipients
	tasks := spool.Drain()
	require.Len(t, tasks, 1)
	require.Equal(t, delivery.TaskFanOut, tasks[0].Name)
	require.Equal(t, "example.com", tasks[0].Arguments.GetString("hostname"))
	require.Equal(t, "https://example.com/@"+userID.Hex(), tasks[0].Arguments.GetString("actor"))

	queued := tasks[0].Arguments.GetMap("activity")
	require.Equal(t, activityURL, queued.GetString(vocab.PropertyID))
	require.Equal(t, []string{"https://remote.example/@carol"}, queued.GetSliceOfString(vocab.PropertyBCC))
}

// TestOutbox2_Publish_EmbeddedActor verifies that the delivery task names the sending actor
// when the activity embeds that actor as an object, because the worker builds its pipeline,
// its followers and its rules from that name
func TestOutbox2_Publish_EmbeddedActor(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)
	userID := primitive.NewObjectID()
	actorURL := "https://example.com/@" + userID.Hex()

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeCreate,
		vocab.PropertyActor:  mapof.Any{vocab.PropertyID: actorURL, vocab.PropertyType: vocab.ActorTypePerson},
		vocab.PropertyTo:     []any{"https://remote.example/@bob"},
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://example.com/notes/1", vocab.PropertyType: vocab.ObjectTypeNote},
	})

	_, err := outbox2.Publish(session, model.ActorTypeUser, userID, activity, model.NewPermissions())
	require.NoError(t, err)

	tasks := spool.Drain()
	require.Len(t, tasks, 1)
	require.Equal(t, actorURL, tasks[0].Arguments.GetString("actor"))
}

// TestOutbox2_Publish_RequiresActor verifies that an activity which names no actor is refused
// before anything is stored or queued, because nothing could sign or route its delivery
func TestOutbox2_Publish_RequiresActor(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)
	userID := primitive.NewObjectID()

	for name, actor := range map[string]any{
		"missing":           nil,
		"empty string":      "",
		"object without id": mapof.Any{vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyName: "Sally"},
		"empty list":        []any{},
	} {
		t.Run(name, func(t *testing.T) {

			activity := mapof.Any{
				vocab.PropertyType:   vocab.ActivityTypeCreate,
				vocab.PropertyTo:     []any{"https://remote.example/@bob"},
				vocab.PropertyBCC:    []any{"https://remote.example/@secret"},
				vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://example.com/notes/1", vocab.PropertyType: vocab.ObjectTypeNote},
			}

			if actor != nil {
				activity[vocab.PropertyActor] = actor
			}

			activityURL, err := outbox2.Publish(session, model.ActorTypeUser, userID, streams.NewDocument(activity), model.NewPermissions())
			require.Error(t, err)
			require.True(t, derp.IsInternal(err))
			require.Empty(t, activityURL)
			require.NotContains(t, err.Error(), "@secret", "the error names the actor, and does not carry the activity")

			// Nothing was stored, and nothing waits on the commit
			count, err := outbox2.Count(session, exp.All())
			require.NoError(t, err)
			require.Zero(t, count)
			require.Empty(t, spool.Drain())
		})
	}
}

// TestOutbox2_QueueDelivery_RequiresActor verifies that the last step before the queue makes
// its own check, so that no caller can queue a fan-out that names no actor
func TestOutbox2_QueueDelivery_RequiresActor(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)

	err := outbox2.queueDelivery(session, streams.NewDocument(mapof.Any{
		vocab.PropertyID:   "https://example.com/activities/1",
		vocab.PropertyType: vocab.ActivityTypeCreate,
		vocab.PropertyBCC:  []any{"https://remote.example/@secret"},
	}))

	require.Error(t, err)
	require.True(t, derp.IsInternal(err))
	require.NotContains(t, err.Error(), "@secret")
	require.Empty(t, spool.Drain())
}

// TestOutbox2_PutUserActivity_IgnoresClientIDs verifies that a client cannot choose the URL of
// its activity, in the `id` spelling or in JSON-LD's `@id`
func TestOutbox2_PutUserActivity_IgnoresClientIDs(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)
	userID := primitive.NewObjectID()
	actorURL := "https://example.com/@" + userID.Hex()

	for name, ids := range map[string]mapof.Any{
		"id":       {vocab.PropertyID: "https://victim.example/activities/1"},
		"@id":      {vocab.PropertyID_Alternate: "https://victim.example/activities/2"},
		"both":     {vocab.PropertyID: "urn:uuid:1", vocab.PropertyID_Alternate: "https://victim.example/activities/3"},
		"neither":  {},
		"empty id": {vocab.PropertyID: "", vocab.PropertyID_Alternate: "https://example.com/@someone-else/pub/outbox/4"},
	} {
		t.Run(name, func(t *testing.T) {

			activity := mapof.Any{
				vocab.PropertyType:   vocab.ActivityTypeCreate,
				vocab.PropertyActor:  actorURL,
				vocab.PropertyTo:     []any{"https://remote.example/@bob"},
				vocab.PropertyObject: mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "hello"},
			}

			for key, value := range ids {
				activity[key] = value
			}

			activityURL, err := outbox2.PutUserActivity(session, userID, streams.NewDocument(activity))
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(activityURL, actorURL+"/pub/outbox/"), activityURL)

			// The sender's inbox copy also queues realtime nudges, so look only at the delivery
			tasks := spool.Drain()
			fanOut := slices.IndexFunc(tasks, func(task queue.Task) bool { return task.Name == delivery.TaskFanOut })
			require.GreaterOrEqual(t, fanOut, 0)

			queued := tasks[fanOut].Arguments.GetMap("activity")
			require.Equal(t, activityURL, queued.GetString(vocab.PropertyID))
			require.NotContains(t, queued, vocab.PropertyID_Alternate)
		})
	}
}

// TestOutbox2_Publish_KeepsCarriedInID verifies that an activity with its own canonical id keeps
// it, and that publishing the same id again stores and sends nothing more
func TestOutbox2_Publish_KeepsCarriedInID(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)
	userID := primitive.NewObjectID()
	const likeURL = "https://example.com/@sender/pub/liked/1"

	newLike := func() streams.Document {
		return streams.NewDocument(mapof.Any{
			vocab.PropertyID:     likeURL,
			vocab.PropertyType:   vocab.ActivityTypeLike,
			vocab.PropertyActor:  "https://example.com/@" + userID.Hex(),
			vocab.PropertyTo:     []any{"https://remote.example/@author"},
			vocab.PropertyObject: "https://remote.example/notes/1",
		})
	}

	activityURL, err := outbox2.Publish(session, model.ActorTypeUser, userID, newLike(), model.NewAnonymousPermissions())
	require.NoError(t, err)
	require.Equal(t, likeURL, activityURL)
	require.Len(t, spool.Drain(), 1)

	activityURL, err = outbox2.Publish(session, model.ActorTypeUser, userID, newLike(), model.NewAnonymousPermissions())
	require.NoError(t, err)
	require.Equal(t, likeURL, activityURL)
	require.Equal(t, int64(1), countOutbox2(t, session), "a replayed id must not store a second row")
	require.Empty(t, spool.Drain(), "a replayed id must not be delivered again")
}

// TestOutbox2_Publish_UnknownActorType verifies that an activity no peer could dereference is refused
func TestOutbox2_Publish_UnknownActorType(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)

	activity := streams.NewDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeCreate})

	_, err := outbox2.Publish(session, "Unknown", primitive.NewObjectID(), activity, model.NewPermissions())
	require.Error(t, err)
	require.Zero(t, countOutbox2(t, session))
	require.Empty(t, spool.Drain())
}

// TestOutbox2_PutUserActivity_UndoActor runs the BUG-62 rule through PutUserActivity, so the test
// fails if the check is ever disconnected from the C2S path
func TestOutbox2_PutUserActivity_UndoActor(t *testing.T) {

	userID := primitive.NewObjectID()
	me := "https://example.com/@" + userID.Hex()
	const bob = "https://remote.example/@bob"

	// Every document loads through this client, so a test can prove that nothing was fetched
	client := &countingClient{}

	undo := func(object any) streams.Document {
		return streams.NewDocument(mapof.Any{
			vocab.PropertyType:   vocab.ActivityTypeUndo,
			vocab.PropertyActor:  me,
			vocab.PropertyTo:     []any{bob},
			vocab.PropertyObject: object,
		}, streams.WithClient(client))
	}

	like := func(actor string) map[string]any {
		return map[string]any{
			vocab.PropertyID:     me + "/pub/liked/1",
			vocab.PropertyType:   vocab.ActivityTypeLike,
			vocab.PropertyActor:  actor,
			vocab.PropertyObject: "https://remote.example/notes/1",
		}
	}

	t.Run("another actor's activity is refused", func(t *testing.T) {
		outbox2, session, spool := newOutbox2PublishTest(t)

		_, err := outbox2.PutUserActivity(session, userID, undo(like("https://other.example/@victim")))
		require.Error(t, err)
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Zero(t, countOutbox2(t, session))
		require.Empty(t, spool.Drain())
	})

	t.Run("the actor's own activity is published", func(t *testing.T) {
		outbox2, session, spool := newOutbox2PublishTest(t)

		_, err := outbox2.PutUserActivity(session, userID, undo(like(me)))
		require.NoError(t, err)
		require.Equal(t, int64(1), countOutbox2(t, session))
		require.Len(t, spool.Drain(), 1)
	})

	t.Run("a bare URL is loaded, and published when the activity is the actor's own", func(t *testing.T) {
		outbox2, session, spool := newOutbox2PublishTest(t)

		client.loads = 0
		client.documents = map[string]map[string]any{me + "/pub/liked/1": like(me)}

		_, err := outbox2.PutUserActivity(session, userID, undo(me+"/pub/liked/1"))
		require.NoError(t, err)
		require.Equal(t, 1, client.loads)
		require.Equal(t, int64(1), countOutbox2(t, session))
		require.Len(t, spool.Drain(), 1)
	})

	t.Run("a bare URL that names another actor's activity is refused", func(t *testing.T) {
		outbox2, session, spool := newOutbox2PublishTest(t)

		client.documents = map[string]map[string]any{"https://other.example.org/likes/1": like("https://other.example/@victim")}

		_, err := outbox2.PutUserActivity(session, userID, undo("https://other.example.org/likes/1"))
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Zero(t, countOutbox2(t, session))
		require.Empty(t, spool.Drain())
	})

	t.Run("a bare URL that cannot be loaded is refused", func(t *testing.T) {
		outbox2, session, spool := newOutbox2PublishTest(t)

		client.documents = nil

		_, err := outbox2.PutUserActivity(session, userID, undo(me+"/pub/liked/1"))
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Zero(t, countOutbox2(t, session))
		require.Empty(t, spool.Drain())
	})

	t.Run("an activity sent as someone else is refused", func(t *testing.T) {
		outbox2, session, _ := newOutbox2PublishTest(t)

		activity := undo(like(me))
		activity.SetProperty(vocab.PropertyActor, "https://example.com/@"+primitive.NewObjectID().Hex())

		_, err := outbox2.PutUserActivity(session, userID, activity)
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Zero(t, countOutbox2(t, session))
	})

	t.Run("an activity that is not an Undo is unaffected", func(t *testing.T) {
		outbox2, session, _ := newOutbox2PublishTest(t)

		announce := undo(like("https://other.example/@victim"))
		announce.SetProperty(vocab.PropertyType, vocab.ActivityTypeAnnounce)

		_, err := outbox2.PutUserActivity(session, userID, announce)
		require.NoError(t, err)
		require.Equal(t, int64(1), countOutbox2(t, session))
	})

}

// recordingEmailer is a followerEmailer that records each Follower it sends to, and what it sent
type recordingEmailer struct {
	sent       []string
	activities []mapof.Any
}

// IsConfigured reports that email can be sent
func (emailer *recordingEmailer) IsConfigured() bool {
	return true
}

// SendFollowerActivity records the Follower's address and the activity, and sends nothing
func (emailer *recordingEmailer) SendFollowerActivity(_ data.Session, follower *model.Follower, activity mapof.Any) error {
	emailer.sent = append(emailer.sent, follower.Actor.EmailAddress)
	emailer.activities = append(emailer.activities, activity)
	return nil
}

// outbox2DeliverTest holds an Outbox2 wired to in-memory followers, rules, and identities
type outbox2DeliverTest struct {
	outbox2  Outbox2
	session  deliverSession
	spool    *postcommit.Tasks
	emailer  *recordingEmailer
	userID   primitive.ObjectID
	actorURL string
}

// newOutbox2DeliverTest returns a delivery fixture for a User on localhost with the provided followers.
// The activity's actor names a public host, so the same-network rule skips it, and no inbox is looked up.
func newOutbox2DeliverTest(t *testing.T, followers ...model.Follower) outbox2DeliverTest {

	t.Helper()

	userID := primitive.NewObjectID()

	for index := range followers {
		followers[index].ParentID = userID
		followers[index].ParentType = model.FollowerTypeUser
	}

	ruleService, _ := newRuleService(&ruleStore{})
	spool := postcommit.NewTasks()
	emailer := &recordingEmailer{}

	return outbox2DeliverTest{
		outbox2: Outbox2{
			followerService: &Follower{},
			identityService: &Identity{},
			ruleService:     ruleService,
			domainEmail:     emailer,
			host:            "http://localhost",
		},
		session: deliverSession{
			context: postcommit.WithContext(context.Background(), spool),
			collections: map[string]data.Collection{
				"Follower": &followerCollection{records: followers},
				"Identity": identityByActor{identities: map[string]model.Identity{}},
				"Rule":     &ruleStore{},
			},
		},
		spool:    spool,
		emailer:  emailer,
		userID:   userID,
		actorURL: "https://sender.example/@" + userID.Hex(),
	}
}

// item returns a stored activity from the fixture's User, with the provided addressing and permissions
func (test outbox2DeliverTest) item(permissions model.Permissions, to ...any) model.OutboxItem {

	item := model.NewOutboxItem()
	item.ActorType = model.ActorTypeUser
	item.ActorID = test.userID
	item.Permissions = permissions
	item.Activity = mapof.Any{
		vocab.PropertyID:     test.actorURL + "/pub/outbox/" + item.ActivityID.Hex(),
		vocab.PropertyType:   vocab.ActivityTypeCreate,
		vocab.PropertyActor:  test.actorURL,
		vocab.PropertyTo:     to,
		vocab.PropertyBCC:    []any{"https://blind.example/@bcc"},
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "http://localhost/notes/1"},
	}
	item.CalcRecipients()

	return item
}

// deliver runs the follower loop over every Follower of the fixture's User
func (test outbox2DeliverTest) deliver(t *testing.T, item *model.OutboxItem) {

	t.Helper()

	loop := followerDelivery{
		identityService: test.outbox2.identityService,
		ruleService:     test.outbox2.ruleService,
		domainEmail:     test.emailer,
		host:            test.outbox2.host,
	}

	recipients := test.outbox2.followerService.RangeFollowers(test.session, model.ActorTypeUser, test.userID)
	require.NoError(t, loop.deliver(test.session, item.ActorType, item.ActorID, item.Activity, item.Permissions, recipients))
}

// followers returns the URI of the fixture User's followers collection
func (test outbox2DeliverTest) followers() string {
	return "http://localhost/@" + test.userID.Hex() + "/pub/followers"
}

// inboxes returns the inbox of every single-recipient delivery task, and fails on any other task
func (test outbox2DeliverTest) inboxes(t *testing.T) []string {

	t.Helper()

	result := make([]string, 0)

	for _, task := range test.spool.Drain() {
		require.Equal(t, sender.OutboxSendToSingleRecipient, task.Name)
		result = append(result, task.Arguments.GetString("inbox"))
	}

	return result
}

// newTestFollower returns an active Follower on localhost who receives by the provided method
func newTestFollower(method string, name string) model.Follower {

	follower := model.NewFollower()
	follower.FollowerID = primitive.NewObjectID()
	follower.Method = method
	follower.StateID = model.FollowerStateActive
	follower.Actor.ProfileURL = "http://localhost/@" + name
	follower.Actor.InboxURL = "http://localhost/@" + name + "/pub/inbox"
	follower.Actor.EmailAddress = name + "@localhost"

	return follower
}

// TestFollowerDelivery_ToFollowers verifies that the loop the legacy outbox uses reaches each
// ActivityPub follower once, and emails only confirmed email followers
func TestFollowerDelivery_ToFollowers(t *testing.T) {

	pending := newTestFollower(model.FollowerMethodEmail, "pending")
	pending.StateID = model.FollowerStatePending

	test := newOutbox2DeliverTest(t,
		newTestFollower(model.FollowerMethodActivityPub, "alice"),
		newTestFollower(model.FollowerMethodEmail, "carol"),
		pending,
	)

	item := test.item(model.NewAnonymousPermissions(), vocab.NamespaceActivityStreamsPublic, test.followers(), "https://remote.example/@dave")
	test.deliver(t, &item)

	// The follower receives one delivery; the actor and addressees are on another network
	require.Equal(t, []string{"http://localhost/@alice/pub/inbox"}, test.inboxes(t))

	// RULE: Email only confirmed Followers (BUG-207 item 2)
	require.Equal(t, []string{"carol@localhost"}, test.emailer.sent)

	// RULE: An email carries the stripped activity, like every other delivery
	require.NotContains(t, test.emailer.activities[0], vocab.PropertyBCC)
	require.Contains(t, item.Activity, vocab.PropertyBCC, "the stored activity keeps its addressing")
}

// TestFollowerDelivery_StripsNestedBlindRecipients verifies that the loop the legacy outbox uses
// removes `bto` and `bcc` from the embedded object too, and leaves the stored activity whole
func TestFollowerDelivery_StripsNestedBlindRecipients(t *testing.T) {

	test := newOutbox2DeliverTest(t,
		newTestFollower(model.FollowerMethodActivityPub, "alice"),
		newTestFollower(model.FollowerMethodEmail, "carol"),
	)

	item := test.item(model.NewAnonymousPermissions(), vocab.NamespaceActivityStreamsPublic, test.followers())
	item.Activity[vocab.PropertyObject] = mapof.Any{
		vocab.PropertyID:  "http://localhost/notes/1",
		vocab.PropertyBTo: []any{"https://blind.example/@nested-bto"},
		vocab.PropertyTag: []any{mapof.Any{vocab.PropertyBCC: "https://blind.example/@nested-bcc"}},
	}

	test.deliver(t, &item)

	// RULE: The body every ActivityPub recipient receives names no blind recipient at any level
	tasks := test.spool.Drain()
	require.Len(t, tasks, 1)

	body := tasks[0].Arguments.GetString("body")
	require.Contains(t, body, "http://localhost/notes/1")
	require.NotContains(t, body, "blind.example")

	// RULE: An email carries the same stripped activity
	require.Len(t, test.emailer.activities, 1)

	emailed, err := json.Marshal(test.emailer.activities[0])
	require.NoError(t, err)
	require.NotContains(t, string(emailed), "blind.example")

	// The stored activity keeps its addressing, because delivery reads it
	stored, err := json.Marshal(item.Activity)
	require.NoError(t, err)
	require.Contains(t, string(stored), "@nested-bto")
	require.Contains(t, string(stored), "@nested-bcc")
	require.Contains(t, item.Activity, vocab.PropertyBCC)
}

// TestFollowerDelivery_CircleOnly verifies that the loop the legacy outbox uses sends nothing to a
// follower outside the activity's audience
func TestFollowerDelivery_CircleOnly(t *testing.T) {

	test := newOutbox2DeliverTest(t,
		newTestFollower(model.FollowerMethodActivityPub, "member"),
		newTestFollower(model.FollowerMethodActivityPub, "outsider"),
		newTestFollower(model.FollowerMethodEmail, "subscriber"),
	)

	// Only "member" holds the circle's privilege
	circleID := primitive.NewObjectID()
	identity := model.NewIdentity()
	identity.ActivityPubActor = "http://localhost/@member"
	identity.PrivilegeIDs = id.Slice{circleID}
	test.session.collections["Identity"] = identityByActor{identities: map[string]model.Identity{identity.ActivityPubActor: identity}}

	item := test.item(model.Permissions{circleID}, test.followers())
	test.deliver(t, &item)

	require.Equal(t, []string{"http://localhost/@member/pub/inbox"}, test.inboxes(t))
	require.Empty(t, test.emailer.sent, "a circle-only post sends no email to a follower outside the circle")
}

// identityByActor is a data.Collection that finds an Identity by its ActivityPub actor. data-mock cannot
// stand in, because it never matches the `deleteDate: 0` clause that Identity.Load adds. Only Load is used.
type identityByActor struct {
	data.Collection
	identities map[string]model.Identity
}

// Load copies the Identity whose actor the criteria name into the target, or answers not found
func (collection identityByActor) Load(criteria exp.Expression, target data.Object, _ ...option.Option) error {

	for actor, identity := range collection.identities {

		// Match the actor, and accept the "not deleted" clause that every Identity load adds
		if criteria.Match(func(predicate exp.Predicate) bool {
			switch predicate.Field {
			case "activityPubActor":
				return predicate.Value == actor
			case "deleteDate":
				return true
			}
			return false
		}) {
			*target.(*model.Identity) = identity
			return nil
		}
	}

	return derp.NotFound("identityByActor.Load", "Identity not found")
}

// TestOutbox2_requireUndoActorMatches verifies that an Undo may reverse only its own actor's
// activities: every object it names must state that actor, and one named by URL is loaded to find out
func TestOutbox2_requireUndoActorMatches(t *testing.T) {

	// BUG-62: the outbox signed and delivered an Undo of another actor's Like (ActivityPub §6.10)
	const me = "https://example.com/@sender"
	const someoneElse = "https://other.example.org/@victim"
	const myLikeURL = "https://example.com/@sender/pub/liked/1"
	const theirLikeURL = "https://other.example.org/@victim/pub/liked/1"
	const noteURL = "https://example.com/notes/1"
	const missingURL = "https://example.com/@sender/pub/liked/404"

	like := func(actor any) map[string]any {
		return map[string]any{
			vocab.PropertyID:     myLikeURL,
			vocab.PropertyType:   vocab.ActivityTypeLike,
			vocab.PropertyActor:  actor,
			vocab.PropertyObject: "https://other.example/notes/1",
		}
	}

	// Every document loads through this client, so each case can say how many it fetched
	client := &countingClient{documents: map[string]map[string]any{
		myLikeURL:    like(me),
		theirLikeURL: like(someoneElse),
		noteURL:      {vocab.PropertyID: noteURL, vocab.PropertyType: vocab.ObjectTypeNote},
	}}

	undoAs := func(actor any, activityType any, object any) streams.Document {

		value := mapof.Any{vocab.PropertyType: activityType}

		if actor != nil {
			value[vocab.PropertyActor] = actor
		}

		if object != nil {
			value[vocab.PropertyObject] = object
		}

		return streams.NewDocument(value, streams.WithClient(client))
	}

	undo := func(object any) streams.Document {
		return undoAs(me, vocab.ActivityTypeUndo, object)
	}

	person := map[string]any{vocab.PropertyType: vocab.ActorTypePerson}

	for name, test := range map[string]struct {
		activity  streams.Document
		forbidden bool
		loads     int
	}{
		// Embedded activities are read as they are, and never loaded
		"own activity":                         {undo(like(me)), false, 0},
		"own activity, actor embedded":         {undo(like(map[string]any{vocab.PropertyID: me})), false, 0},
		"another actor's activity":             {undo(like(someoneElse)), true, 0},
		"another actor, embedded":              {undo(like(map[string]any{vocab.PropertyID: someoneElse})), true, 0},
		"several objects, all the actor's own": {undo([]any{like(me), like(me)}), false, 0},
		"one of several objects is not":        {undo([]any{like(me), like(someoneElse)}), true, 0},
		"first of several objects is not":      {undo([]any{like(someoneElse), like(me)}), true, 0},

		// RULE: The first actor of a list decides, as it does for the Undo itself
		"first of several actors is the actor": {undo(like([]any{me, someoneElse})), false, 0},
		"first of several actors is not":       {undo(like([]any{someoneElse, me})), true, 0},
		"first actor has no id":                {undo(like([]any{person, me})), true, 0},

		// RULE: An object that states no actor is refused, and not left to the receiver
		"embedded object with no actor": {undo(map[string]any{vocab.PropertyType: vocab.ActivityTypeLike}), true, 0},
		"embedded actor with no id":     {undo(like(person)), true, 0},
		"embedded actor is empty":       {undo(like("")), true, 0},
		"object named only by an id":    {undo(map[string]any{vocab.PropertyID: myLikeURL}), true, 0},
		"object is not a document":      {undo(42), true, 0},

		// RULE: An object named by its URL is loaded, and the activity found there is checked
		"bare URL of the actor's own activity":  {undo(myLikeURL), false, 1},
		"bare URL of another actor's activity":  {undo(theirLikeURL), true, 1},
		"bare URL that cannot be loaded":        {undo(missingURL), true, 1},
		"bare string that is not a URL":         {undo("not a url"), true, 0},
		"bare URL of an object with no actor":   {undo(noteURL), true, 1},
		"bare URL beside an embedded activity":  {undo([]any{myLikeURL, like(me)}), false, 1},
		"bare URL of another, beside the own":   {undo([]any{like(me), theirLikeURL}), true, 1},
		"the check stops at the first mismatch": {undo([]any{like(someoneElse), myLikeURL}), true, 0},

		// RULE: Any spelling of the Undo type is checked
		"Undo listed first":                {undoAs(me, []any{vocab.ActivityTypeUndo, "Other"}, like(someoneElse)), true, 0},
		"Undo listed second":               {undoAs(me, []any{"Other", vocab.ActivityTypeUndo}, like(someoneElse)), true, 0},
		"Undo listed second, own activity": {undoAs(me, []any{"Other", vocab.ActivityTypeUndo}, like(me)), false, 0},

		// RULE: The Undo itself must name its actor
		"Undo with no actor":         {undoAs(nil, vocab.ActivityTypeUndo, like(me)), true, 0},
		"Undo with an empty actor":   {undoAs("", vocab.ActivityTypeUndo, like("")), true, 0},
		"Undo whose actor has no id": {undoAs(person, vocab.ActivityTypeUndo, like(person)), true, 0},

		// Nothing else is this function's business
		"no object":                     {undo(nil), false, 0},
		"not an Undo":                   {undoAs(me, vocab.ActivityTypeAnnounce, like(someoneElse)), false, 0},
		"not an Undo, object by URL":    {undoAs(me, vocab.ActivityTypeAnnounce, theirLikeURL), false, 0},
		"type is spelled in lower case": {undoAs(me, "undo", like(someoneElse)), false, 0},
		"no type":                       {undoAs(me, nil, like(someoneElse)), false, 0},
	} {
		t.Run(name, func(t *testing.T) {

			client.loads = 0

			err := requireUndoActorMatches(test.activity)

			if test.forbidden {
				require.Error(t, err)
				require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
			} else {
				require.NoError(t, err)
			}

			require.Equal(t, test.loads, client.loads, "documents loaded")
		})
	}
}

// countingClient is a streams.Client that counts each Load. It serves the documents it holds,
// and refuses every other URL.
type countingClient struct {
	loads     int
	documents map[string]map[string]any
}

// SetRootClient does nothing, because this client wraps no other
func (client *countingClient) SetRootClient(streams.Client) {}

// Load records the attempt, then returns the document held for the URL or refuses it
func (client *countingClient) Load(uri string, _ ...any) (streams.Document, error) {

	client.loads++

	if document, found := client.documents[uri]; found {
		return streams.NewDocument(document, streams.WithClient(client)), nil
	}

	return streams.NilDocument(), derp.Internal("countingClient.Load", "Loading is not allowed in this test", uri)
}

// Save does nothing, because nothing in these tests writes to the cache
func (client *countingClient) Save(streams.Document) error {
	return nil
}

// Delete does nothing, because nothing in these tests writes to the cache
func (client *countingClient) Delete(string) error {
	return nil
}

// TestLastPageSize verifies how many items the last page holds, for every remainder and for the inputs
// that leave no last page at all
func TestLastPageSize(t *testing.T) {

	// test checks the size of the last page for one total and page size
	test := func(totalItems int64, pageSize int, expected int64) {
		require.Equal(t, expected, lastPageSize(totalItems, pageSize), "totalItems: %d, pageSize: %d", totalItems, pageSize)
	}

	test(1, 60, 1)
	test(59, 60, 59)
	test(60, 60, 60)
	test(61, 60, 1)
	test(120, 60, 60)
	test(121, 60, 1)
	test(7, 3, 1)
	test(9, 3, 3)
	test(5, 1, 1)
	test(math.MaxInt64, 60, math.MaxInt64%60)

	// Nothing to page, or no page to put it on
	test(0, 60, 0)
	test(-1, 60, 0)
	test(math.MinInt64, 60, 0)
	test(10, 0, 0)
	test(10, -60, 0)
}

// TestOutbox2_ErrorsCarryNoActivity verifies that every error Outbox2 writes about an activity names
// it by its id, and never carries the activity, whose content and blind recipients are private
func TestOutbox2_ErrorsCarryNoActivity(t *testing.T) {

	// O1 and O13: these errors attached the whole activity or OutboxItem, blind recipients
	// included, and the mongo reporter stores every detail in ErrorLog
	userID := primitive.NewObjectID()
	actorURL := "https://example.com/@" + userID.Hex()

	// requireNoActivity checks one error for the activity's content and its blind recipient
	requireNoActivity := func(t *testing.T, err error) {
		t.Helper()
		require.Error(t, err)
		secretcheck.RequireAbsent(t, err, "the private message body")
		secretcheck.RequireAbsent(t, err, "hidden-recipient")
	}

	// newActivity returns a direct message from the provided actor
	newActivity := func(actor string) mapof.Any {
		return mapof.Any{
			vocab.PropertyType:  vocab.ActivityTypeCreate,
			vocab.PropertyActor: actor,
			vocab.PropertyTo:    []string{"https://remote.example/@recipient"},
			vocab.PropertyBCC:   []string{"https://remote.example/@hidden-recipient"},
			vocab.PropertyObject: mapof.Any{
				vocab.PropertyType:    vocab.ObjectTypeNote,
				vocab.PropertyContent: "the private message body",
			},
		}
	}

	// newItem returns the direct message as an outbox stores it
	newItem := func() model.OutboxItem {
		item := model.NewOutboxItem()
		item.ActorType = model.ActorTypeUser
		item.ActorID = userID
		item.Activity = newActivity(actorURL)
		item.CalcRecipients()
		return item
	}

	outbox2, session, _ := newOutbox2PublishTest(t)

	t.Run("an actor that is not a User", func(t *testing.T) {
		_, err := outbox2.PutUserActivity(session, userID, streams.NewDocument(newActivity("https://remote.example/@mallory")))
		requireNoActivity(t, err)
	})

	t.Run("an actor that is another User", func(t *testing.T) {
		_, err := outbox2.PutUserActivity(session, userID, streams.NewDocument(newActivity("https://example.com/@"+primitive.NewObjectID().Hex())))
		requireNoActivity(t, err)
	})

	t.Run("a failed delete", func(t *testing.T) {
		item := newItem()
		requireNoActivity(t, outbox2.Delete(brokenSession{}, &item, "test"))
	})

	t.Run("a failed delete of an actor's outbox", func(t *testing.T) {

		item := newItem()
		session := brokenSession{records: map[string][]data.Object{"OutboxItem": {&item}}}

		err := outbox2.DeleteByActor(session, model.ActorTypeUser, userID)
		require.Error(t, err, "a failed delete must not read as success")
		requireNoActivity(t, err)
	})
}

/******************************************
 * Untested Paths
 *
 * Send and Publish cannot fail at queueDelivery,
 * because each has already refused an activity with
 * no actor, which is queueDelivery's only error.
 ******************************************/

// svcaOutbox2 returns an Outbox2 on example.com, with an Inbox service, on a real MongoDB
func svcaOutbox2(t *testing.T) (*Outbox2, svcaSession) {

	t.Helper()

	locator := Locator{host: "https://example.com"}
	service := Outbox2{locator: &locator, host: "https://example.com", inboxService: &Inbox{}}

	return &service, svcaMongo(t)
}

// svcaSaveOutboxItem stores one OutboxItem for an actor, and returns it
func svcaSaveOutboxItem(t *testing.T, session data.Session, actorType string, actorID primitive.ObjectID, mutate func(*model.OutboxItem)) model.OutboxItem {

	t.Helper()

	item := model.NewOutboxItem()
	item.ActorType = actorType
	item.ActorID = actorID
	item.URL = "https://example.com/pub/outbox/" + item.ActivityID.Hex()
	item.Permissions = model.NewAnonymousPermissions()

	if mutate != nil {
		mutate(&item)
	}

	require.NoError(t, session.Collection("OutboxItem").Save(&item, "test setup"))
	return item
}

// TestOutbox2_Lifecycle verifies that Refresh takes every dependency from the Factory
func TestOutbox2_Lifecycle(t *testing.T) {

	factory := svcaFactory("social.example")
	service := NewOutbox2()
	require.Equal(t, "", service.host)

	service.Refresh(factory)
	service.Close()

	require.Same(t, factory.Inbox(), service.inboxService)
	require.Same(t, factory.ActivityStream(), service.activityService)
	require.Same(t, factory.Follower(), service.followerService)
	require.Same(t, factory.Circle(), service.circleService)
	require.Same(t, factory.Privilege(), service.privilegeService)
	require.Same(t, factory.Identity(), service.identityService)
	require.Same(t, factory.Rule(), service.ruleService)
	require.Same(t, factory.EncryptionKey(), service.keyService)
	require.Same(t, factory.Relay(), service.relayService)
	require.Same(t, factory.Locator(), service.locator)
	require.Equal(t, factory.Email(), service.domainEmail)
	require.Equal(t, factory.Outbox(), service.legacyOutbox)
	require.Equal(t, factory.ActivityStream(), service.objectCache)
	require.Equal(t, importedStreamFinder{importItemService: factory.ImportItem(), streamService: factory.Stream()}, service.importedObjects)
	require.Nil(t, service.queue)
	require.NotNil(t, service.floodgate)
	require.NotNil(t, service.getSendLocator)
	require.Equal(t, "https://social.example", service.host)
}

// TestOutbox2_NewAndSchema verifies the empty item and the schema that the service hands out
func TestOutbox2_NewAndSchema(t *testing.T) {

	service := NewOutbox2()

	first := service.New()
	second := service.New()
	require.False(t, first.ActivityID.IsZero())
	require.NotEqual(t, first.ActivityID, second.ActivityID)
	require.Zero(t, first.CreateDate)

	// The schema reads the fields of an OutboxItem
	first.ActivityType = vocab.ActivityTypeCreate
	value, err := service.Schema().Get(&first, "activityType")
	require.NoError(t, err)
	require.Equal(t, vocab.ActivityTypeCreate, value)
}

// TestOutbox2_RangeByActorType verifies that each named range reads only its own actor's outbox
func TestOutbox2_RangeByActorType(t *testing.T) {

	service, session := svcaOutbox2(t)

	userID := primitive.NewObjectID()
	streamID := primitive.NewObjectID()
	searchQueryID := primitive.NewObjectID()

	user := svcaSaveOutboxItem(t, session, model.ActorTypeUser, userID, nil)
	stream := svcaSaveOutboxItem(t, session, model.ActorTypeStream, streamID, nil)
	searchQuery := svcaSaveOutboxItem(t, session, model.ActorTypeSearchQuery, searchQueryID, nil)
	searchDomain := svcaSaveOutboxItem(t, session, model.ActorTypeSearchDomain, primitive.NilObjectID, nil)
	application := svcaSaveOutboxItem(t, session, model.ActorTypeApplication, primitive.NilObjectID, nil)

	// The same ID under another actor type, and a deleted row, are never returned
	svcaSaveOutboxItem(t, session, model.ActorTypeStream, userID, nil)
	svcaSaveOutboxItem(t, session, model.ActorTypeUser, userID, func(item *model.OutboxItem) { item.DeleteDate = 1 })

	// check defines one range, and the single item it must yield
	check := func(name string, want model.OutboxItem, load func() (iter.Seq[model.OutboxItem], error)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			items, err := load()
			require.NoError(t, err)
			require.Equal(t, []primitive.ObjectID{want.ActivityID}, activityIDs(slices.Collect(items)))
		})
	}

	check("RangeByUser", user, func() (iter.Seq[model.OutboxItem], error) { return service.RangeByUser(session, userID) })
	check("RangeByStream", stream, func() (iter.Seq[model.OutboxItem], error) { return service.RangeByStream(session, streamID) })
	check("RangeBySearchQuery", searchQuery, func() (iter.Seq[model.OutboxItem], error) {
		return service.RangeBySearchQuery(session, searchQueryID)
	})
	check("RangeBySearchDomain", searchDomain, func() (iter.Seq[model.OutboxItem], error) { return service.RangeBySearchDomain(session) })
	check("RangeByApplication", application, func() (iter.Seq[model.OutboxItem], error) { return service.RangeByApplication(session) })

	t.Run("options reach the query", func(t *testing.T) {
		svcaSaveOutboxItem(t, session, model.ActorTypeUser, userID, nil)
		items, err := service.RangeByUser(session, userID, option.MaxRows(1))
		require.NoError(t, err)
		require.Len(t, slices.Collect(items), 1)
	})

	t.Run("LoadByID needs the actor type and the actor ID to match", func(t *testing.T) {
		loaded := model.NewOutboxItem()
		require.NoError(t, service.LoadByID(session, model.ActorTypeStream, streamID, stream.ActivityID, &loaded))
		require.Equal(t, stream.URL, loaded.URL)

		require.True(t, derp.IsNotFound(service.LoadByID(session, model.ActorTypeUser, streamID, stream.ActivityID, &loaded)))
		require.True(t, derp.IsNotFound(service.LoadByID(session, model.ActorTypeStream, userID, stream.ActivityID, &loaded)))
		require.True(t, derp.IsNotFound(service.LoadByID(session, model.ActorTypeStream, streamID, primitive.NilObjectID, &loaded)))
	})

	t.Run("HasObject is TRUE only for a Create or an Update", func(t *testing.T) {
		const objectID = "https://example.com/notes/1"
		actorID := primitive.NewObjectID()

		has, err := service.HasObject(session, model.ActorTypeUser, actorID, objectID)
		require.NoError(t, err)
		require.False(t, has)

		svcaSaveOutboxItem(t, session, model.ActorTypeUser, actorID, func(item *model.OutboxItem) {
			item.ObjectID = objectID
			item.ActivityType = vocab.ActivityTypeDelete
		})

		has, err = service.HasObject(session, model.ActorTypeUser, actorID, objectID)
		require.NoError(t, err)
		require.False(t, has, "a Delete names the object, and withdraws it")

		svcaSaveOutboxItem(t, session, model.ActorTypeUser, actorID, func(item *model.OutboxItem) {
			item.ObjectID = objectID
			item.ActivityType = vocab.ActivityTypeUpdate
		})

		has, err = service.HasObject(session, model.ActorTypeUser, actorID, objectID)
		require.NoError(t, err)
		require.True(t, has)

		has, err = service.HasObject(session, model.ActorTypeStream, actorID, objectID)
		require.NoError(t, err)
		require.False(t, has)
	})

	t.Run("DeleteByActor removes every row of one actor", func(t *testing.T) {
		require.NoError(t, service.DeleteByActor(session, model.ActorTypeUser, userID))

		items, err := service.RangeByUser(session, userID)
		require.NoError(t, err)
		require.Empty(t, slices.Collect(items))

		// The delete is physical, and leaves the other actors alone
		count, err := session.Collection("OutboxItem").Count(exp.Equal("actorId", userID).AndEqual("actorType", model.ActorTypeUser).AndEqual("deleteDate", 0))
		require.NoError(t, err)
		require.Zero(t, count)

		remaining, err := service.RangeByStream(session, streamID)
		require.NoError(t, err)
		require.Len(t, slices.Collect(remaining), 1)

		// An actor with no rows is not an error
		require.NoError(t, service.DeleteByActor(session, model.ActorTypeUser, primitive.NewObjectID()))
	})
}

// TestOutbox2_PutUserActivity_Refusals verifies each activity that a User may not publish
func TestOutbox2_PutUserActivity_Refusals(t *testing.T) {

	outbox2, session, spool := newOutbox2PublishTest(t)
	userID := primitive.NewObjectID()
	actorURL := "https://example.com/@" + userID.Hex()

	// checkErr defines one activity that is refused with the given status
	checkErr := func(name string, activity mapof.Any, wantCode int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			activityURL, err := outbox2.PutUserActivity(session, userID, svcaDocument(activity))
			require.Equal(t, wantCode, derp.ErrorCode(err))
			require.Empty(t, activityURL)
			require.Empty(t, spool.Drain())
			require.Zero(t, countOutbox2(t, session))
		})
	}

	note := mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "hello"}
	to := []any{"https://remote.example/@bob"}

	checkErr("a public activity is not implemented", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: actorURL, vocab.PropertyObject: note,
		vocab.PropertyTo: []any{vocab.NamespaceActivityStreamsPublic},
	}, http.StatusNotImplemented)

	checkErr("an activity that is public only in cc is not implemented", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: actorURL, vocab.PropertyObject: note,
		vocab.PropertyTo: to, vocab.PropertyCC: []any{"as:Public"},
	}, http.StatusNotImplemented)

	checkErr("an activity with no actor is a bad request", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyObject: note, vocab.PropertyTo: to,
	}, http.StatusBadRequest)

	checkErr("an actor on another host is a bad request", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: "https://evil.example/@" + userID.Hex(), vocab.PropertyObject: note, vocab.PropertyTo: to,
	}, http.StatusBadRequest)

	checkErr("an actor named by username is refused", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: "https://example.com/@alice", vocab.PropertyObject: note, vocab.PropertyTo: to,
	}, http.StatusInternalServerError)

	checkErr("an actor URL with a path after the ID is refused", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: actorURL + "/pub/followers", vocab.PropertyObject: note, vocab.PropertyTo: to,
	}, http.StatusInternalServerError)

	checkErr("another User on this host is forbidden", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: "https://example.com/@" + primitive.NewObjectID().Hex(), vocab.PropertyObject: note, vocab.PropertyTo: to,
	}, http.StatusForbidden)

	checkErr("an Undo of another actor's activity is forbidden", mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeUndo, vocab.PropertyActor: actorURL, vocab.PropertyTo: to,
		vocab.PropertyObject: mapof.Any{vocab.PropertyType: vocab.ActivityTypeLike, vocab.PropertyActor: "https://remote.example/@bob"},
	}, http.StatusForbidden)
}

// TestOutbox2_PutUserActivity_Loopback verifies what is written to the actor's own inbox, and when
func TestOutbox2_PutUserActivity_Loopback(t *testing.T) {

	service, session := svcaOutbox2(t)
	userID := primitive.NewObjectID()
	actorURL := "https://example.com/@" + userID.Hex()

	// selfAddressed returns a private activity that names its own actor as a recipient
	selfAddressed := func() streams.Document {
		return svcaDocument(mapof.Any{
			vocab.AtContext:         vocab.ContextTypeActivityStreams,
			vocab.PropertyType:      vocab.ActivityTypeCreate,
			vocab.PropertyActor:     actorURL,
			vocab.PropertyTo:        []any{actorURL},
			vocab.PropertyContext:   "https://example.com/contexts/1",
			vocab.PropertyPublished: "2026-11-01T09:00:00Z",
			vocab.PropertyObject: mapof.Any{
				vocab.PropertyID:        "https://example.com/objects/1",
				vocab.PropertyType:      "KeyPackage",
				vocab.PropertyMediaType: "message/mls",
			},
		})
	}

	countInbox := func() int64 {
		count, err := session.Collection("Inbox").Count(exp.Equal("userId", userID))
		require.NoError(t, err)
		return count
	}

	t.Run("an activity addressed to its own actor is stored in that actor's inbox", func(t *testing.T) {

		activityURL, err := service.PutUserActivity(session, userID, selfAddressed())
		require.NoError(t, err)
		require.Contains(t, session.taskNames(), "Delivery:FanOut")

		inboxActivity := model.NewInboxActivity()
		require.NoError(t, session.Collection("Inbox").Load(exp.Equal("userId", userID), &inboxActivity))
		require.Equal(t, activityURL, inboxActivity.ActivityID)
		require.Equal(t, actorURL, inboxActivity.ActorID)
		require.Equal(t, "https://example.com/contexts/1", inboxActivity.Context)
		require.Equal(t, vocab.ActivityTypeCreate, inboxActivity.ActivityType)
		require.Equal(t, "KeyPackage", inboxActivity.ObjectType)
		require.Equal(t, "https://example.com/objects/1", inboxActivity.ObjectID)
		require.Equal(t, "message/mls", inboxActivity.MediaType)
		require.False(t, inboxActivity.IsPublic)
		require.Equal(t, time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC).UnixMilli(), inboxActivity.PublishedDate)
		require.InDelta(t, time.Now().UnixMilli(), inboxActivity.ReceivedDate, 60000)
		require.Equal(t, activityURL, inboxActivity.RawActivity[vocab.PropertyID])
	})

	t.Run("a message addressed to someone else is stored there too, as the sender's own copy", func(t *testing.T) {
		before := countInbox()
		activity := selfAddressed()
		activity.SetProperty(vocab.PropertyTo, []any{"https://remote.example/@bob"})

		_, err := service.PutUserActivity(session, userID, activity)
		require.NoError(t, err)
		require.Equal(t, before+1, countInbox())
	})

	t.Run("any other activity addressed to someone else is not", func(t *testing.T) {
		before := countInbox()
		activity := selfAddressed()
		activity.SetProperty(vocab.PropertyType, vocab.ActivityTypeLike)
		activity.SetProperty(vocab.PropertyTo, []any{"https://remote.example/@bob"})

		_, err := service.PutUserActivity(session, userID, activity)
		require.NoError(t, err)
		require.Equal(t, before, countInbox())
	})

	t.Run("a failed inbox write fails the request, after the outbox row is stored", func(t *testing.T) {
		before := countOutbox2(t, session)
		session.drainTasks()
		session.fail("Inbox.Save")
		defer session.heal()

		activityURL, err := service.PutUserActivity(session, userID, selfAddressed())
		svcaRequireFault(t, err)
		require.Equal(t, "service.Outbox2.PutUserActivity", derp.Location(err))
		require.Empty(t, activityURL)

		// Only the transaction around the request removes the row and its queued delivery
		require.Equal(t, before+1, countOutbox2(t, session))
		require.Equal(t, []string{"Delivery:FanOut"}, session.taskNames())
	})

	t.Run("a failed outbox write stores and queues nothing", func(t *testing.T) {
		before := countOutbox2(t, session)
		session.drainTasks()
		session.fail("OutboxItem.Save")
		defer session.heal()

		_, err := service.PutUserActivity(session, userID, selfAddressed())
		svcaRequireFault(t, err)
		require.Equal(t, "Publishing activity", derp.Message(err))
		require.Empty(t, session.taskNames())

		session.heal()
		require.Equal(t, before, countOutbox2(t, session))
	})
}

// TestOutbox2_Publish_OnceByURL verifies against a real MongoDB that a carried-in id is published once
func TestOutbox2_Publish_OnceByURL(t *testing.T) {

	service, session := svcaOutbox2(t)
	userID := primitive.NewObjectID()
	actorURL := "https://example.com/@" + userID.Hex()
	const likeURL = "https://example.com/likes/1"

	like := func() streams.Document {
		return svcaDocument(mapof.Any{
			vocab.PropertyID:     likeURL,
			vocab.PropertyType:   vocab.ActivityTypeLike,
			vocab.PropertyActor:  actorURL,
			vocab.PropertyTo:     []any{"https://remote.example/@bob"},
			vocab.PropertyObject: "https://remote.example/notes/1",
		})
	}

	first, err := service.Publish(session, model.ActorTypeUser, userID, like(), model.NewPermissions())
	require.NoError(t, err)
	require.Equal(t, likeURL, first)
	require.Equal(t, []string{"Delivery:FanOut"}, session.taskNames())

	// The stored row describes the Like
	item := model.NewOutboxItem()
	require.NoError(t, service.Load(session, exp.Equal("url", likeURL), &item))
	require.Equal(t, vocab.ActivityTypeLike, item.ActivityType)
	require.Equal(t, "https://remote.example/notes/1", item.ObjectID)
	require.Equal(t, []string{"https://remote.example/@bob"}, []string(item.Recipients))
	require.Empty(t, item.Permissions)

	// A second publish of the same id returns it, and stores and sends nothing
	second, err := service.Publish(session, model.ActorTypeStream, primitive.NewObjectID(), like(), model.NewAnonymousPermissions())
	require.NoError(t, err)
	require.Equal(t, likeURL, second)
	require.Empty(t, session.taskNames())
	require.Equal(t, int64(1), countOutbox2(t, session))

	// A deleted row with the same URL does not count as published, and makes way for the new one
	deletedURL := "https://example.com/likes/deleted"
	svcaSaveOutboxItem(t, session, model.ActorTypeUser, userID, func(item *model.OutboxItem) {
		item.URL = deletedURL
		item.DeleteDate = 1
	})

	again := like()
	again.SetProperty(vocab.PropertyID, deletedURL)
	third, err := service.Publish(session, model.ActorTypeUser, userID, again, model.NewPermissions())
	require.NoError(t, err)
	require.Equal(t, deletedURL, third)
	require.Equal(t, []string{"Delivery:FanOut"}, session.taskNames())
	require.Equal(t, int64(2), countOutbox2(t, session))

	t.Run("a failed lookup stores nothing", func(t *testing.T) {
		session.fail("OutboxItem.Count")
		defer session.heal()
		activityURL, err := service.Publish(session, model.ActorTypeUser, userID, like(), model.NewPermissions())
		svcaRequireFault(t, err)
		require.Equal(t, "Checking for a published activity", derp.Message(err))
		require.Empty(t, activityURL)
		require.Empty(t, session.taskNames())
	})

	t.Run("a failed save queues nothing", func(t *testing.T) {
		session.fail("OutboxItem.Save")
		defer session.heal()
		activity := like()
		activity.SetProperty(vocab.PropertyID, "")
		activityURL, err := service.Publish(session, model.ActorTypeUser, userID, activity, model.NewPermissions())
		svcaRequireFault(t, err)
		require.Equal(t, "Saving Outbox2 activity", derp.Message(err))
		require.Empty(t, activityURL)
		require.Empty(t, session.taskNames())
	})
}

// TestOutbox2_Send_QueuesTheActivityAsGiven verifies the task that a record-less send queues
func TestOutbox2_Send_QueuesTheActivityAsGiven(t *testing.T) {

	session := svcaMemory(t)
	service := Outbox2{host: "https://example.com:8443"}

	activity := mapof.Any{
		vocab.PropertyID:     "https://example.com/@alice#updates/1",
		vocab.PropertyType:   vocab.ActivityTypeUpdate,
		vocab.PropertyActor:  mapof.Any{vocab.PropertyID: "https://example.com/@alice", vocab.PropertyType: vocab.ActorTypePerson},
		vocab.PropertyBCC:    []any{"https://remote.example/@carol"},
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://example.com/@alice"},
	}

	require.NoError(t, service.Send(session, activity))

	tasks := session.drainTasks()
	require.Len(t, tasks, 1)
	require.Equal(t, delivery.TaskFanOut, tasks[0].Name)
	require.Equal(t, "example.com", tasks[0].Arguments["hostname"], "the port is dropped from the routing hostname")
	require.Equal(t, "https://example.com/@alice", tasks[0].Arguments["actor"], "an embedded actor is named by its id")
	require.EqualValues(t, activity, tasks[0].Arguments["activity"], "blind recipients travel with the task")

	// Nothing is stored
	require.Zero(t, countOutbox2(t, session))

	// checkErr defines one activity that Send refuses
	checkErr := func(name string, activity mapof.Any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := service.Send(session, activity)
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
			require.Equal(t, "service.Outbox2.Send", derp.Location(err))
			require.Empty(t, session.drainTasks())
		})
	}

	checkErr("a nil activity", nil)
	checkErr("an empty activity", mapof.Any{})
	checkErr("an empty actor", mapof.Any{vocab.PropertyActor: ""})
	checkErr("an embedded actor with no id", mapof.Any{vocab.PropertyActor: mapof.Any{vocab.PropertyType: vocab.ActorTypePerson}})
	checkErr("an actor that is a number", mapof.Any{vocab.PropertyActor: 42})
}

// TestOutbox2_PagingSummary_ShrinkingOutbox verifies that an outbox that shrank after it was counted pages from the start
func TestOutbox2_PagingSummary_ShrinkingOutbox(t *testing.T) {

	service, session := svcaOutbox2(t)
	userID := primitive.NewObjectID()
	anonymous := model.NewAnonymousPermissions()

	for range 2 {
		svcaSaveOutboxItem(t, session, model.ActorTypeUser, userID, nil)
	}

	// The count says ten, which leaves two on the last page, and only two rows are left to read
	session.countAs("OutboxItem", 10)

	totalItems, lastPageDate, err := service.PagingSummary(session, model.ActorTypeUser, userID, anonymous, "", 4)
	require.NoError(t, err)
	require.Equal(t, int64(10), totalItems, "the stale count is still reported")
	require.Equal(t, int64(math.MaxInt64), lastPageDate)

	// A huge count with a tiny page never overflows the last page's size
	session.countAs("OutboxItem", math.MaxInt64)
	totalItems, lastPageDate, err = service.PagingSummary(session, model.ActorTypeUser, userID, anonymous, "https://remote.example/@bob", 1)
	require.NoError(t, err)
	require.Equal(t, int64(math.MaxInt64), totalItems)
	require.NotEqual(t, int64(math.MaxInt64), lastPageDate)
}

// TestOutbox2_DatabaseErrors verifies that each database failure is wrapped and returned
func TestOutbox2_DatabaseErrors(t *testing.T) {

	service := Outbox2{}
	actorID := primitive.NewObjectID()
	anonymous := model.NewAnonymousPermissions()

	// checkErr defines one call that must report the failed method, from the named location
	checkErr := func(name string, fault string, wantLocation string, call func(session svcaSession) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call(svcaMemory(t).fail(fault))
			svcaRequireFault(t, err)
			require.Equal(t, wantLocation, derp.Location(err))
		})
	}

	checkErr("Count returns a failed count", "OutboxItem.Count", "service.svcaSession", func(session svcaSession) error {
		_, err := service.Count(session, exp.All())
		return err
	})

	checkErr("Query returns a failed query", "OutboxItem.Query", "service.svcaSession", func(session svcaSession) error {
		result, err := service.Query(session, exp.All())
		require.Empty(t, result)
		return err
	})

	checkErr("Range wraps a failed iterator", "OutboxItem.Iterator", "service.Outbox2.Range", func(session svcaSession) error {
		result, err := service.RangeByUser(session, actorID)
		require.Nil(t, result)
		return err
	})

	checkErr("Load wraps a failed load", "OutboxItem.Load", "service.Outbox2.Load", func(session svcaSession) error {
		item := model.NewOutboxItem()
		return service.LoadByID(session, model.ActorTypeUser, actorID, item.ActivityID, &item)
	})

	checkErr("Save wraps a failed save", "OutboxItem.Save", "service.Outbox2.Save", func(session svcaSession) error {
		item := model.NewOutboxItem()
		return service.Save(session, &item, "test")
	})

	checkErr("Delete wraps a failed delete", "OutboxItem.HardDelete", "service.Outbox2.Delete", func(session svcaSession) error {
		item := model.NewOutboxItem()
		return service.Delete(session, &item, "test")
	})

	checkErr("QueryByParentAndDate wraps a failed query", "OutboxItem.Query", "service.Outbox2.QueryByParentAndDate", func(session svcaSession) error {
		result, err := service.QueryByParentAndDate(session, model.ActorTypeUser, actorID, anonymous, "", math.MaxInt64, 10)
		require.Nil(t, result)
		return err
	})

	checkErr("CountByParent wraps a failed count", "OutboxItem.Count", "service.Outbox2.CountByParent", func(session svcaSession) error {
		count, err := service.CountByParent(session, model.ActorTypeUser, actorID, anonymous, "")
		require.Zero(t, count)
		return err
	})

	checkErr("PagingSummary wraps a failed count", "OutboxItem.Count", "service.Outbox2.PagingSummary", func(session svcaSession) error {
		_, _, err := service.PagingSummary(session, model.ActorTypeUser, actorID, anonymous, "", 10)
		return err
	})

	checkErr("PagingSummary wraps a failed query for the oldest items", "OutboxItem.Query", "service.Outbox2.PagingSummary", func(session svcaSession) error {
		totalItems, lastPageDate, err := service.PagingSummary(session.countAs("OutboxItem", 25), model.ActorTypeUser, actorID, anonymous, "", 10)
		require.Zero(t, totalItems)
		require.Zero(t, lastPageDate)
		return err
	})

	checkErr("HasObject wraps a failed count", "OutboxItem.Count", "service.Outbox2.HasObject", func(session svcaSession) error {
		has, err := service.HasObject(session, model.ActorTypeUser, actorID, "https://example.com/notes/1")
		require.False(t, has)
		return err
	})

	checkErr("RemoveByObjectID wraps a failed iterator", "OutboxItem.Iterator", "service.Outbox2.RemoveByObjectID", func(session svcaSession) error {
		return service.RemoveByObjectID(session, model.ActorTypeUser, actorID, "https://example.com/notes/1")
	})

	checkErr("removeByActivityURL wraps a failed iterator", "OutboxItem.Iterator", "service.Outbox2.removeByActivityURL", func(session svcaSession) error {
		return service.removeByActivityURL(session, model.ActorTypeUser, actorID, "https://example.com/activities/1")
	})

	checkErr("DeleteByActor wraps a failed iterator", "OutboxItem.Iterator", "service.Outbox2.DeleteByActor", func(session svcaSession) error {
		return service.DeleteByActor(session, model.ActorTypeUser, actorID)
	})

	t.Run("an empty object or URL removes nothing, and reads nothing", func(t *testing.T) {
		session := svcaMemory(t).fail("OutboxItem.Iterator")
		require.NoError(t, service.RemoveByObjectID(session, model.ActorTypeUser, actorID, ""))
		require.NoError(t, service.removeByActivityURL(session, model.ActorTypeUser, actorID, ""))
	})

	t.Run("a caller with no permissions reads nothing", func(t *testing.T) {
		session := svcaMemory(t).fail("OutboxItem.Query", "OutboxItem.Count")

		result, err := service.QueryByParentAndDate(session, model.ActorTypeUser, actorID, nil, "https://remote.example/@bob", math.MaxInt64, 10)
		require.NoError(t, err)
		require.Empty(t, result)
		require.NotNil(t, result)

		count, err := service.CountByParent(session, model.ActorTypeUser, actorID, model.NewPermissions(), "https://remote.example/@bob")
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("a failed delete stops removeAll", func(t *testing.T) {
		session := svcaMongo(t)
		const objectID = "https://example.com/notes/1"
		svcaSaveOutboxItem(t, session, model.ActorTypeUser, actorID, func(item *model.OutboxItem) { item.ObjectID = objectID })

		err := service.RemoveByObjectID(session.fail("OutboxItem.HardDelete"), model.ActorTypeUser, actorID, objectID)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Outbox2.removeAll", derp.Location(err))
	})

	t.Run("DeleteByActor returns every failed delete", func(t *testing.T) {
		session := svcaMongo(t)
		svcaSaveOutboxItem(t, session, model.ActorTypeUser, actorID, nil)
		svcaSaveOutboxItem(t, session, model.ActorTypeUser, actorID, nil)

		require.Error(t, service.DeleteByActor(session.fail("OutboxItem.HardDelete"), model.ActorTypeUser, actorID))

		session.heal()
		count, err := service.Count(session, exp.Equal("actorId", actorID))
		require.NoError(t, err)
		require.Equal(t, int64(2), count)
	})
}

// TestVisibleCriteria verifies which rows an unsigned and a signed caller may read
func TestVisibleCriteria(t *testing.T) {

	actorID := primitive.NewObjectID()
	groupID := primitive.NewObjectID()
	const signer = "https://remote.example/@bob"

	// match reports whether a row with the given values satisfies the criteria
	match := func(criteria exp.Expression, row map[string]any) bool {
		return criteria.Match(func(predicate exp.Predicate) bool {

			value, exists := row[predicate.Field]

			if !exists {
				return false
			}

			if predicate.Operator == exp.OperatorIn {
				return slices.Contains(predicate.Value.(model.Permissions), value.(primitive.ObjectID))
			}

			return value == predicate.Value
		})
	}

	row := func(extra map[string]any) map[string]any {
		result := map[string]any{"actorType": model.ActorTypeUser, "actorId": actorID}
		for key, value := range extra {
			result[key] = value
		}
		return result
	}

	unsigned := visibleCriteria(model.ActorTypeUser, actorID, model.Permissions{groupID}, "")
	signed := visibleCriteria(model.ActorTypeUser, actorID, model.Permissions{groupID}, signer)

	require.True(t, match(unsigned, row(map[string]any{"permissions": groupID})))
	require.False(t, match(unsigned, row(map[string]any{"permissions": primitive.NewObjectID()})))
	require.False(t, match(unsigned, row(map[string]any{"recipients": signer})), "an unsigned caller is no recipient")
	require.False(t, match(unsigned, map[string]any{"actorType": model.ActorTypeStream, "actorId": actorID, "permissions": groupID}))

	require.True(t, match(signed, row(map[string]any{"permissions": groupID})))
	require.True(t, match(signed, row(map[string]any{"recipients": signer})))
	require.True(t, match(signed, row(map[string]any{"activity.actor": signer})))
	require.False(t, match(signed, row(map[string]any{"recipients": signer + "/followers"})), "only an exact match counts")
	require.False(t, match(signed, map[string]any{"actorType": model.ActorTypeUser, "actorId": primitive.NewObjectID(), "recipients": signer}))
}

// FuzzLastPageSize verifies that the last page is never empty, and never larger than a page
func FuzzLastPageSize(f *testing.F) {

	f.Add(int64(0), 10)
	f.Add(int64(7), 3)
	f.Add(int64(9), 3)
	f.Add(int64(math.MaxInt64), 1)
	f.Add(int64(math.MinInt64), math.MinInt)
	f.Add(int64(1), math.MaxInt)
	f.Add(int64(-1), 0)

	f.Fuzz(func(t *testing.T, totalItems int64, pageSize int) {

		result := lastPageSize(totalItems, pageSize)

		if totalItems < 1 || pageSize < 1 {
			require.Zero(t, result)
			return
		}

		require.GreaterOrEqual(t, result, int64(1))
		require.LessOrEqual(t, result, int64(pageSize))
		require.LessOrEqual(t, result, totalItems)
		require.Zero(t, (totalItems-result)%int64(pageSize), "the pages before the last are all full")
	})
}

// FuzzRequireUndoActorMatches verifies that only an Undo is ever refused, and never with a panic
func FuzzRequireUndoActorMatches(f *testing.F) {

	f.Add("Undo", "https://example.com/@alice", "https://example.com/@alice")
	f.Add("Undo", "https://example.com/@alice", "https://remote.example/@bob")
	f.Add("Undo", "", "")
	f.Add("Create", "", "https://remote.example/@bob")
	f.Add("undo", "a", "b")
	f.Add("\xff", "\x00", "")

	f.Fuzz(func(t *testing.T, activityType string, actor string, objectActor string) {

		activity := svcaDocument(map[string]any{
			vocab.PropertyType:   activityType,
			vocab.PropertyActor:  actor,
			vocab.PropertyObject: map[string]any{vocab.PropertyType: vocab.ActivityTypeLike, vocab.PropertyActor: objectActor},
		})

		err := requireUndoActorMatches(activity)

		if activityType != vocab.ActivityTypeUndo {
			require.NoError(t, err)
			return
		}

		// An Undo passes only when both actors are the same, and not empty
		if (actor != "") && (actor == objectActor) {
			require.NoError(t, err)
			return
		}

		require.True(t, derp.IsForbidden(err))
	})
}

// TestOutbox2_Publish_NoURLForActorType verifies that an actor type with no outbox route stores and sends nothing
func TestOutbox2_Publish_NoURLForActorType(t *testing.T) {

	// TestOutbox2_Publish_UnknownActorType sends no actor, so it is refused before a URL is minted
	outbox2, session, spool := newOutbox2PublishTest(t)

	for _, actorType := range []string{"Unknown", "", "user", model.ActorTypeUser + " "} {

		activity := svcaDocument(mapof.Any{
			vocab.PropertyType:  vocab.ActivityTypeCreate,
			vocab.PropertyActor: "https://example.com/@someone",
		})

		activityURL, err := outbox2.Publish(session, actorType, primitive.NewObjectID(), activity, model.NewPermissions())
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err), "actor type %q", actorType)
		require.Equal(t, "Cannot mint an activity URL for this actor type", derp.Message(err))
		require.Empty(t, activityURL)
		require.Empty(t, activity.ID(), "the activity is not stamped")
	}

	require.Zero(t, countOutbox2(t, session))
	require.Empty(t, spool.Drain())

	// The server's own actors mint a URL with no actor ID in it
	for actorType, prefix := range map[string]string{
		model.ActorTypeApplication:  "https://example.com/@application/pub/outbox/",
		model.ActorTypeSearchDomain: "https://example.com/@search/pub/outbox/",
	} {
		activity := svcaDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeFollow, vocab.PropertyActor: "https://example.com/@application"})
		activityURL, err := outbox2.Publish(session, actorType, primitive.NilObjectID, activity, model.NewPermissions())
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(activityURL, prefix), activityURL)
	}
}
