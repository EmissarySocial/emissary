package service

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests cover the two decisions that keep a User's reactions consistent: which existing
// Responses a new one displaces (conflictingResponses) and whether it displaces anything at all
// (responseIsUnchanged). They use a hand-built data.Collection fake for the same reason as
// collectionItem_test.go -- benpate/data-mock matches on the raw bson tag string and can't match
// the model's `,omitempty` fields.
//
// SetResponse itself is not exercised here: Save and Delete reach into the NewsFeed, Outbox,
// User, and ActivityStream services, which are concrete structs rather than interfaces.

/******************************************
 * responseStore -- an in-memory data.Collection that matches Responses on the fields
 * QueryByUserAndObject uses: userId, object, deleteDate.
 ******************************************/

// responseStore is an in-memory data.Collection of Responses, used by the tests in this file
type responseStore struct {
	records    []model.Response
	queryCount int // number of times Query has been called (proves the gate short-circuits before any read)
}

// Context implements the interface, returning a background context
func (c *responseStore) Context() context.Context { return context.Background() }

// Count implements the data.Collection interface. Unused by these tests.
func (c *responseStore) Count(exp.Expression, ...option.Option) (int64, error) {
	return 0, derp.NotFound("test", "unused")
}

// Query implements the data.Collection interface. Unused by these tests.
func (c *responseStore) Query(target any, criteria exp.Expression, _ ...option.Option) error {

	c.queryCount++

	result, ok := target.(*[]model.Response)

	if !ok {
		return derp.Internal("test", "unexpected target type")
	}

	for _, record := range c.records {
		if matchesResponse(criteria, record) {
			*result = append(*result, record)
		}
	}

	return nil
}

// Iterator implements the data.Collection interface. Unused by these tests.
func (c *responseStore) Iterator(exp.Expression, ...option.Option) (data.Iterator, error) {
	return nil, derp.NotFound("test", "unused")
}

// Load implements the data.Collection interface. Unused by these tests.
func (c *responseStore) Load(exp.Expression, data.Object, ...option.Option) error {
	return derp.NotFound("test", "unused")
}

// Save implements the data.Collection interface. Unused by these tests.
func (c *responseStore) Save(data.Object, string) error {
	return derp.NotFound("test", "unused")
}

// Delete implements the data.Collection interface. Unused by these tests.
func (c *responseStore) Delete(data.Object, string) error {
	return derp.NotFound("test", "unused")
}

// HardDelete implements the data.Collection interface. Unused by these tests.
func (c *responseStore) HardDelete(exp.Expression) error {
	return derp.NotFound("test", "unused")
}

// matchesResponse reports whether a record satisfies an equality criteria on
// userId / object / deleteDate.
func matchesResponse(criteria exp.Expression, record model.Response) bool {

	// Any unsupported field or operator conservatively counts as "no match".
	return criteria.Match(func(predicate exp.Predicate) bool {

		if predicate.Operator != exp.OperatorEqual {
			return false
		}

		switch predicate.Field {

		case "userId":
			value, ok := predicate.Value.(primitive.ObjectID)
			return ok && record.UserID == value

		case "object":
			value, ok := predicate.Value.(string)
			return ok && record.Object == value

		case "deleteDate":
			value, ok := predicate.Value.(int)
			return ok && record.DeleteDate == int64(value)

		default:
			return false
		}
	})
}

// responseSession is a data.Session that hands out a single responseStore
type responseSession struct {
	store data.Collection
}

// Collection implements the data.Session interface, returning this stub's single collection
func (s responseSession) Collection(string) data.Collection { return s.store }

// Context implements the interface, returning a background context
func (s responseSession) Context() context.Context { return context.Background() }

// Close implements the interface. The stub holds no resources to release.
func (s responseSession) Close() {}

// newResponseService returns a Response service backed by the provided store
func newResponseService(store data.Collection) (*Response, responseSession) {
	service := NewResponse()
	return &service, responseSession{store: store}
}

// newTestResponse builds a persisted Response owned by the provided User.
func newTestResponse(userID primitive.ObjectID, object string, responseType string, content string) model.Response {

	response := model.NewResponse()
	response.UserID = userID
	response.Actor = "https://example.test/@user"
	response.Object = object
	response.Type = responseType
	response.Content = content

	return response
}

/******************************************
 * conflictingResponses
 ******************************************/

// A Like displaces an existing Dislike on the same object -- the mutual-exclusivity rule.
func TestResponse_ConflictingResponses_LikeDisplacesDislike(t *testing.T) {

	userID := primitive.NewObjectID()
	store := &responseStore{records: []model.Response{
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeDislike, ""),
	}}

	service, session := newResponseService(store)
	result, err := service.conflictingResponses(session, userID, "https://example.test/post", vocab.ActivityTypeLike)

	require.Nil(t, err)
	require.Len(t, result, 1)
	require.Equal(t, vocab.ActivityTypeDislike, result[0].Type)
}

// A Like leaves an existing Announce alone -- sharing and liking are not contradictory.
func TestResponse_ConflictingResponses_LikeIgnoresAnnounce(t *testing.T) {

	userID := primitive.NewObjectID()
	store := &responseStore{records: []model.Response{
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeAnnounce, ""),
	}}

	service, session := newResponseService(store)
	result, err := service.conflictingResponses(session, userID, "https://example.test/post", vocab.ActivityTypeLike)

	require.Nil(t, err)
	require.Empty(t, result)
}

// A Like displaces a previous Like, so a repeat replaces rather than duplicates.
func TestResponse_ConflictingResponses_LikeDisplacesLike(t *testing.T) {

	userID := primitive.NewObjectID()
	store := &responseStore{records: []model.Response{
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeLike, ""),
	}}

	service, session := newResponseService(store)
	result, err := service.conflictingResponses(session, userID, "https://example.test/post", vocab.ActivityTypeLike)

	require.Nil(t, err)
	require.Len(t, result, 1)
	require.Equal(t, vocab.ActivityTypeLike, result[0].Type)
}

// The pre-fix corruption (a Like AND a Dislike coexisting) is reported in full, so that
// SetResponse clears both and the contradiction is repaired on the next reaction.
func TestResponse_ConflictingResponses_ReportsExistingContradiction(t *testing.T) {

	userID := primitive.NewObjectID()
	store := &responseStore{records: []model.Response{
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeLike, ""),
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeDislike, ""),
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeAnnounce, ""),
	}}

	service, session := newResponseService(store)
	result, err := service.conflictingResponses(session, userID, "https://example.test/post", vocab.ActivityTypeLike)

	require.Nil(t, err)
	require.Len(t, result, 2)
}

// Reactions belonging to other Users, or to other Objects, are never displaced.
func TestResponse_ConflictingResponses_ScopedToUserAndObject(t *testing.T) {

	userID := primitive.NewObjectID()
	store := &responseStore{records: []model.Response{
		newTestResponse(primitive.NewObjectID(), "https://example.test/post", vocab.ActivityTypeLike, ""),
		newTestResponse(userID, "https://example.test/other", vocab.ActivityTypeLike, ""),
	}}

	service, session := newResponseService(store)
	result, err := service.conflictingResponses(session, userID, "https://example.test/post", vocab.ActivityTypeLike)

	require.Nil(t, err)
	require.Empty(t, result)
}

// A soft-deleted Response is invisible, matching the notDeleted() read semantics.
func TestResponse_ConflictingResponses_IgnoresDeleted(t *testing.T) {

	userID := primitive.NewObjectID()
	deleted := newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeLike, "")
	deleted.DeleteDate = 1

	store := &responseStore{records: []model.Response{deleted}}

	service, session := newResponseService(store)
	result, err := service.conflictingResponses(session, userID, "https://example.test/post", vocab.ActivityTypeLike)

	require.Nil(t, err)
	require.Empty(t, result)
}

// A database failure is reported, never silently read as "nothing conflicts" -- which would
// let SetResponse write a duplicate on top of a reaction it simply failed to see.
func TestResponse_ConflictingResponses_ReportsQueryError(t *testing.T) {

	service, session := newResponseService(&brokenResponseStore{})
	result, err := service.conflictingResponses(session, primitive.NewObjectID(), "https://example.test/post", vocab.ActivityTypeLike)

	require.NotNil(t, err)
	require.Nil(t, result)
}

// brokenResponseStore is a responseStore whose Query always fails.
type brokenResponseStore struct {
	responseStore
}

// Query implements the data.Collection interface. Unused by these tests.
func (c *brokenResponseStore) Query(any, exp.Expression, ...option.Option) error {
	return derp.Internal("test", "database is on fire")
}

/******************************************
 * responseIsUnchanged
 ******************************************/

// The idempotency guard: repeating an identical Like changes nothing.
func TestResponse_IsUnchanged_RepeatedLike(t *testing.T) {

	existing := []model.Response{
		newTestResponse(primitive.NewObjectID(), "https://example.test/post", vocab.ActivityTypeLike, ""),
	}

	require.True(t, responseIsUnchanged(existing, vocab.ActivityTypeLike, ""))
}

// A first-time reaction has work to do.
func TestResponse_IsUnchanged_NoExistingResponse(t *testing.T) {
	require.False(t, responseIsUnchanged([]model.Response{}, vocab.ActivityTypeLike, ""))
	require.False(t, responseIsUnchanged(nil, vocab.ActivityTypeLike, ""))
}

// Switching from Dislike to Like is a real change.
func TestResponse_IsUnchanged_SwitchingType(t *testing.T) {

	existing := []model.Response{
		newTestResponse(primitive.NewObjectID(), "https://example.test/post", vocab.ActivityTypeDislike, ""),
	}

	require.False(t, responseIsUnchanged(existing, vocab.ActivityTypeLike, ""))
}

// Same type, different content (e.g. changing an emoji) is a real change.
func TestResponse_IsUnchanged_DifferentContent(t *testing.T) {

	existing := []model.Response{
		newTestResponse(primitive.NewObjectID(), "https://example.test/post", vocab.ActivityTypeLike, "👍"),
	}

	require.False(t, responseIsUnchanged(existing, vocab.ActivityTypeLike, "❤️"))
	require.True(t, responseIsUnchanged(existing, vocab.ActivityTypeLike, "👍"))
}

// Two coexisting reactions are always a contradiction to resolve, never a no-op -- even when one
// of them is the exact reaction being set. This is what makes SetResponse repair pre-fix data.
func TestResponse_IsUnchanged_ContradictionIsNeverUnchanged(t *testing.T) {

	userID := primitive.NewObjectID()
	existing := []model.Response{
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeLike, ""),
		newTestResponse(userID, "https://example.test/post", vocab.ActivityTypeDislike, ""),
	}

	require.False(t, responseIsUnchanged(existing, vocab.ActivityTypeLike, ""))
}

/******************************************
 * validateReactionTarget
 ******************************************/

// loaderThatFails returns a loadDocument fake that always fails, and records whether it was called.
func loaderThatFails(called *bool) func(string) (streams.Document, error) {
	return func(string) (streams.Document, error) {
		*called = true
		return streams.NilDocument(), derp.NotFound("test", "object does not exist")
	}
}

// A malformed / non-http(s) URL is rejected WITHOUT ever hitting the network -- the cheap syntactic
// gate must short-circuit before the loader runs.
func TestResponse_ValidateReactionTarget_InvalidURL(t *testing.T) {

	loaderCalled := false
	service, _ := newResponseService(&responseStore{})
	service.loadDocument = loaderThatFails(&loaderCalled)

	for _, url := range []string{"", "not-a-url", "javascript:alert(1)", "/relative/path", "ftp://example.test/x"} {
		object, err := service.validateReactionTarget(url)

		require.NotNil(t, err, "url %q should be rejected", url)
		require.True(t, object.IsNil())
		require.False(t, loaderCalled, "url %q must be rejected before the loader is called", url)
	}
}

// A well-formed URL that does not resolve to a real object is rejected -- this is the nonexistent
// local object / arbitrary external URL case from the bug report.
func TestResponse_ValidateReactionTarget_Unresolvable(t *testing.T) {

	loaderCalled := false
	service, _ := newResponseService(&responseStore{})
	service.loadDocument = loaderThatFails(&loaderCalled)

	object, err := service.validateReactionTarget("https://example.com/000000000000000000000000-does-not-exist")

	require.NotNil(t, err)
	require.True(t, object.IsNil())
	require.True(t, loaderCalled, "a valid URL must be resolved through the loader")
}

// A well-formed URL that resolves is accepted, and the loaded document is returned for reuse.
func TestResponse_ValidateReactionTarget_Valid(t *testing.T) {

	service, _ := newResponseService(&responseStore{})
	service.loadDocument = func(url string) (streams.Document, error) {
		return streams.NewDocument(mapof.Any{"id": url, "attributedTo": "https://example.com/@author"}), nil
	}

	object, err := service.validateReactionTarget("https://example.com/post")

	require.Nil(t, err)
	require.Equal(t, "https://example.com/post", object.ID())
	require.Equal(t, "https://example.com/@author", object.AttributedTo().ID())
}

/******************************************
 * SetResponse -- validation gate
 ******************************************/

// SetResponse rejects a malformed target and, crucially, writes NOTHING: the gate runs before the
// conflict query, so the store is never even read.
func TestResponse_SetResponse_RejectsInvalidURL(t *testing.T) {

	loaderCalled := false
	store := &responseStore{}
	service, session := newResponseService(store)
	service.loadDocument = loaderThatFails(&loaderCalled)

	user := model.NewUser()

	err := service.SetResponse(session, &user, "not-a-url", vocab.ActivityTypeLike, "")

	require.NotNil(t, err)
	require.False(t, loaderCalled)
	require.Zero(t, store.queryCount, "a rejected target must not reach the conflict query")
}

// SetResponse rejects a well-formed but unresolvable target (nonexistent local object or arbitrary
// external URL) and, again, writes nothing.
func TestResponse_SetResponse_RejectsUnresolvableTarget(t *testing.T) {

	loaderCalled := false
	store := &responseStore{}
	service, session := newResponseService(store)
	service.loadDocument = loaderThatFails(&loaderCalled)

	user := model.NewUser()

	err := service.SetResponse(session, &user, "https://evil.example.com/anything", vocab.ActivityTypeLike, "")

	require.NotNil(t, err)
	require.True(t, loaderCalled)
	require.Zero(t, store.queryCount, "a rejected target must not reach the conflict query")
}

// TestResponse_ReactionAudience verifies that each reaction names exactly who receives it, because
// delivery reads addressing alone
func TestResponse_ReactionAudience(t *testing.T) {

	const authorURL = "https://remote.example/@author"

	service := Response{}
	user := model.NewUser()
	user.ProfileURL = "https://example.com/@sarah"

	// test addresses one reaction and checks its `to` and `cc`
	test := func(name string, responseType string, author string, expectedTo []string, expectedCC []string) {
		t.Run(name, func(t *testing.T) {

			response := model.NewResponse()
			response.Type = responseType
			activity := mapof.Any{}

			service.reactionAudience(&user, &response, activity, author)

			require.Equal(t, expectedTo, activity.GetSliceOfString(vocab.PropertyTo))
			require.Equal(t, expectedCC, activity.GetSliceOfString(vocab.PropertyCC))
		})
	}

	test("a Like reaches its author alone", vocab.ActivityTypeLike, authorURL, []string{authorURL}, []string{})
	test("a Dislike reaches its author alone", vocab.ActivityTypeDislike, authorURL, []string{authorURL}, []string{})
	test("a Like with no author reaches no one", vocab.ActivityTypeLike, "", []string{}, []string{})
	test("an Announce is public, and reaches followers and the author", vocab.ActivityTypeAnnounce, authorURL, []string{vocab.NamespaceActivityStreamsPublic}, []string{"https://example.com/@sarah/pub/followers", authorURL})
	test("an Announce with no author still reaches followers", vocab.ActivityTypeAnnounce, "", []string{vocab.NamespaceActivityStreamsPublic}, []string{"https://example.com/@sarah/pub/followers"})
}

/******************************************
 * Pinning tests for the rest of response_.go
 *
 * These run SetResponse, Save, and Delete through
 * real NewsFeed, User, Rule, and Outbox2 services
 * on a throwaway database, and skip without one.
 ******************************************/

// svcbResponseTest is a Response service wired to real collaborators, and the User who reacts
type svcbResponseTest struct {
	service   *Response
	session   data.Session
	tasks     *postcommit.Tasks
	user      model.User
	documents svcbClient
	feed      svcbNewsFeedTest
}

// svcbPostURL is the post that the response tests react to, and svcbAuthorURL is its author
const svcbPostURL = "https://example.org/notes/1"

// svcbAuthorURL is the author of the post that the response tests react to
const svcbAuthorURL = "https://example.org/users/author"

// svcbNewResponseTest returns a Response service on a new database that contains one User and one loadable post
func svcbNewResponseTest(t *testing.T) svcbResponseTest {

	t.Helper()

	feed := svcbNewNewsFeedTest(t)

	user := model.NewUser()
	user.UserID = feed.userID
	user.ProfileURL = "https://example.com/@" + feed.userID.Hex()
	require.NoError(t, feed.session.Collection("User").Save(&user, "test"))

	documents := svcbClient{
		svcbPostURL: mapof.Any{
			vocab.PropertyID:           svcbPostURL,
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyAttributedTo: svcbAuthorURL,
		},
	}

	removals := &removalRecorder{}
	userService := NewUser()
	ruleService := NewRule()

	service := NewResponse()
	service.newsFeedService = feed.service
	service.userService = &userService
	service.ruleService = &ruleService
	service.host = "https://example.com"
	service.loadDocument = func(url string) (streams.Document, error) { return documents.Load(url) }
	service.outbox2Service = &Outbox2{
		locator:      &Locator{host: "https://example.com"},
		host:         "https://example.com",
		legacyOutbox: removals,
		objectCache:  removals,
	}

	return svcbResponseTest{
		service:   &service,
		session:   feed.session,
		tasks:     feed.tasks,
		user:      user,
		documents: documents,
		feed:      feed,
	}
}

// stored returns the User's live Responses to the test post, as "Type:Content", sorted
func (test svcbResponseTest) stored(t *testing.T) []string {

	t.Helper()

	responses, err := test.service.QueryByUserAndObject(test.session, test.user.UserID, svcbPostURL)
	require.NoError(t, err)

	result := make([]string, 0, len(responses))

	for _, response := range responses {
		result = append(result, response.Type+":"+response.Content)
	}

	slices.Sort(result)
	return result
}

// published returns each activity queued for delivery since the last call, as "Type to recipients"
func (test svcbResponseTest) published(t *testing.T) []string {

	t.Helper()

	result := make([]string, 0)

	for _, task := range test.tasks.Drain() {

		activity, ok := task.Arguments["activity"].(mapof.Any)

		if !ok {
			continue
		}

		document := streams.NewDocument(activity)
		result = append(result, document.Type()+" to "+strings.Join(addressIDs(activity, vocab.PropertyTo), ","))
	}

	return result
}

// blockAuthor stores a Rule for this test's User that blocks the author of the test post
func (test svcbResponseTest) blockAuthor(t *testing.T) {

	t.Helper()

	rule := model.NewRule()
	rule.UserID = test.user.UserID
	rule.Type = model.RuleTypeActor
	rule.Action = model.RuleActionBlock
	rule.Trigger = svcbAuthorURL
	rule.MatchKey = model.ActorMatchKeys(svcbAuthorURL)[0]

	require.NoError(t, test.session.Collection("Rule").Save(&rule, "test"))
}

// TestResponse_Lifecycle pins that Refresh links the service to its factory, and loads targets through the App client
func TestResponse_Lifecycle(t *testing.T) {

	factory := &Factory{serverFactory: &lifecycleServerFactory{}}
	factory.config.Hostname = "example.com"

	service := NewResponse()
	require.Nil(t, service.loadDocument)

	service.Refresh(factory)
	require.Same(t, factory.ActivityStream(), service.activityStreamService)
	require.Same(t, factory.ImportItem(), service.importItemService)
	require.Same(t, factory.NewsFeed(), service.newsFeedService)
	require.Same(t, factory.Outbox2(), service.outbox2Service)
	require.Same(t, factory.Rule(), service.ruleService)
	require.Same(t, factory.User(), service.userService)
	require.Equal(t, "https://example.com", service.host)
	require.NotNil(t, service.loadDocument)

	service.Close()
	require.Equal(t, "https://example.com", service.host)
}

// TestResponse_Refresh_LoadsThroughTheAppClient pins that a refreshed service resolves targets from the ActivityStream cache
func TestResponse_Refresh_LoadsThroughTheAppClient(t *testing.T) {

	factory := &Factory{serverFactory: &lifecycleServerFactory{}}
	factory.config.Hostname = "localhost"

	service := NewResponse()
	service.Refresh(factory)

	// The loader reads the service's ActivityStream on every call, so a cache can be put in its place
	service.activityStreamService = newLikesTestService(t)
	svcbSaveNote(t, service.activityStreamService, svcbPostURL, "", "", "")

	document, err := service.validateReactionTarget(svcbPostURL)
	require.NoError(t, err)
	require.Equal(t, svcbPostURL, document.ID())
	require.Equal(t, svcbActorURL, document.AttributedTo().ID())
}

// TestResponse_ModelService pins the fixed answers of the ModelService methods
func TestResponse_ModelService(t *testing.T) {

	service := NewResponse()

	t.Run("ObjectType names the collection", func(t *testing.T) {
		require.Equal(t, "Response", service.ObjectType())
	})

	t.Run("ObjectNew returns a Response with an ID of its own", func(t *testing.T) {
		first, ok := service.ObjectNew().(*model.Response)
		require.True(t, ok)
		second, ok := service.ObjectNew().(*model.Response)
		require.True(t, ok)
		require.False(t, first.ResponseID.IsZero())
		require.NotEqual(t, first.ResponseID, second.ResponseID)
	})

	t.Run("ObjectID reads a Response's ID, and is zero for anything else", func(t *testing.T) {
		response := model.NewResponse()
		user := model.NewUser()
		require.Equal(t, response.ResponseID, service.ObjectID(&response))
		require.Equal(t, primitive.NilObjectID, service.ObjectID(&user))
		require.Equal(t, primitive.NilObjectID, service.ObjectID(nil))
	})

	t.Run("ObjectSave and ObjectDelete refuse anything but a Response", func(t *testing.T) {
		user := model.NewUser()
		require.True(t, derp.IsInternal(service.ObjectSave(brokenSession{}, &user, "test")))
		require.True(t, derp.IsInternal(service.ObjectSave(brokenSession{}, nil, "test")))
		require.True(t, derp.IsInternal(service.ObjectDelete(brokenSession{}, &user, "test")))
		require.True(t, derp.IsInternal(service.ObjectDelete(brokenSession{}, nil, "test")))
	})

	t.Run("ObjectUserCan refuses everyone", func(t *testing.T) {
		response := model.NewResponse()
		owner := model.Authorization{DomainOwner: true, UserID: response.UserID}
		require.True(t, derp.IsUnauthorized(service.ObjectUserCan(&response, owner, "view")))
		require.True(t, derp.IsUnauthorized(service.ObjectUserCan(nil, model.NewAuthorization(), "")))
	})

	t.Run("Schema refuses a Response with no actor, object, or type", func(t *testing.T) {
		response := model.NewResponse()
		err := service.Schema().Validate(&response)
		require.Error(t, err)
	})
}

// TestResponse_Save pins what Save validates, and that it marks the reaction on the User's NewsItems
func TestResponse_Save(t *testing.T) {

	test := svcbNewResponseTest(t)
	newsItem := test.feed.saveItem(t, svcbPostURL, 1)

	t.Run("a Like is stored, and shown on the NewsItem for the post", func(t *testing.T) {
		response := newTestResponse(test.user.UserID, svcbPostURL, vocab.ActivityTypeLike, "")
		require.NoError(t, test.service.Save(test.session, &response, "test"))

		loaded := model.NewResponse()
		require.NoError(t, test.service.LoadByID(test.session, test.user.UserID, response.ResponseID, &loaded))
		require.Equal(t, svcbPostURL, loaded.Object)
		require.Equal(t, vocab.ActivityTypeLike, loaded.Type)
		require.Equal(t, response.ResponseID, test.feed.reload(t, newsItem.NewsItemID).Response[vocab.ActivityTypeLike])

		require.Empty(t, test.published(t), "Save alone publishes nothing")
	})

	// checkErr confirms that Save refuses the Response
	checkErr := func(name string, mutate func(*model.Response)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			response := newTestResponse(test.user.UserID, "https://example.org/notes/refused", vocab.ActivityTypeLike, "")
			mutate(&response)
			require.Error(t, test.service.Save(test.session, &response, "test"))

			count, err := test.service.Count(test.session, exp.Equal("_id", response.ResponseID))
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}

	checkErr("an unknown type is refused", func(response *model.Response) { response.Type = "Flag" })
	checkErr("an empty type is refused", func(response *model.Response) { response.Type = "" })
	checkErr("a lower case type is refused", func(response *model.Response) { response.Type = "like" })
	checkErr("an object that is not a URL is refused", func(response *model.Response) { response.Object = "not a url" })
	checkErr("an empty object is refused", func(response *model.Response) { response.Object = "" })
	checkErr("an actor that is not a URL is refused", func(response *model.Response) { response.Actor = "@user" })
	checkErr("an empty actor is refused", func(response *model.Response) { response.Actor = "" })
	checkErr("content over 256 characters is refused", func(response *model.Response) { response.Content = strings.Repeat("x", 257) })

	t.Run("a failed write is returned", func(t *testing.T) {
		response := newTestResponse(test.user.UserID, svcbPostURL, vocab.ActivityTypeAnnounce, "")
		svcbRequireFault(t, test.service.Save(svcbFailing(test.session, "Response.Save"), &response, "test"))
	})

	t.Run("a failed NewsItem update is returned after the Response is stored", func(t *testing.T) {
		response := newTestResponse(test.user.UserID, svcbPostURL, vocab.ActivityTypeAnnounce, "")
		svcbRequireFault(t, test.service.Save(svcbFailing(test.session, "NewsFeed.Query"), &response, "test"))

		count, err := test.service.Count(test.session, exp.Equal("_id", response.ResponseID))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)
	})

	t.Run("ObjectSave stores a Response", func(t *testing.T) {
		response := newTestResponse(test.user.UserID, "https://example.org/notes/2", vocab.ActivityTypeDislike, "")
		require.NoError(t, test.service.ObjectSave(test.session, &response, "test"))

		object, err := test.service.ObjectLoad(test.session, exp.Equal("_id", response.ResponseID))
		require.NoError(t, err)
		require.Equal(t, response.ID(), object.ID())
	})
}

// TestResponse_Reads pins the reads: each is scoped as its name says, and none returns a deleted Response
func TestResponse_Reads(t *testing.T) {

	test := svcbNewResponseTest(t)
	otherUserID := primitive.NewObjectID()

	// save stores one Response directly, with a fixed create date
	save := func(userID primitive.ObjectID, object string, responseType string, content string, createDate int64) model.Response {
		response := newTestResponse(userID, object, responseType, content)
		response.Actor = "https://example.com/@" + userID.Hex()
		response.CreateDate = createDate
		require.NoError(t, test.session.Collection("Response").Save(&response, "test"))
		return response
	}

	like := save(test.user.UserID, svcbPostURL, vocab.ActivityTypeLike, "👍", 100)
	announce := save(test.user.UserID, svcbPostURL, vocab.ActivityTypeAnnounce, "", 200)
	secondLike := save(test.user.UserID, "https://example.org/notes/2", vocab.ActivityTypeLike, "👍", 300)
	otherLike := save(otherUserID, svcbPostURL, vocab.ActivityTypeLike, "🎉", 400)

	gone := save(test.user.UserID, "https://example.org/notes/3", vocab.ActivityTypeLike, "", 500)
	require.NoError(t, test.session.Collection("Response").Delete(&gone, "test"))

	// ids returns the IDs of a list of Responses, in order
	ids := func(responses []model.Response) []primitive.ObjectID {
		result := make([]primitive.ObjectID, 0, len(responses))
		for _, response := range responses {
			result = append(result, response.ResponseID)
		}
		return result
	}

	t.Run("Count", func(t *testing.T) {
		count, err := test.service.Count(test.session, exp.All())
		require.NoError(t, err)
		require.Equal(t, int64(4), count)
	})

	t.Run("Query and ObjectQuery", func(t *testing.T) {
		responses, err := test.service.Query(test.session, exp.Equal("userId", test.user.UserID), option.SortAsc("createDate"))
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{like.ResponseID, announce.ResponseID, secondLike.ResponseID}, ids(responses))

		result := make([]model.Response, 0)
		require.NoError(t, test.service.ObjectQuery(test.session, &result, exp.Equal("userId", otherUserID)))
		require.Equal(t, []primitive.ObjectID{otherLike.ResponseID}, ids(result))
	})

	t.Run("List", func(t *testing.T) {
		iterator, err := test.service.List(test.session, exp.Equal("userId", otherUserID))
		require.NoError(t, err)

		response := model.NewResponse()
		require.True(t, iterator.Next(&response))
		require.Equal(t, otherLike.ResponseID, response.ResponseID)
		require.False(t, iterator.Next(&response))
		require.NoError(t, iterator.Close())
	})

	t.Run("Range and RangeByUserID", func(t *testing.T) {
		responses, err := test.service.Range(test.session, exp.Equal("type", vocab.ActivityTypeAnnounce))
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{announce.ResponseID}, ids(slices.Collect(responses)))

		responses, err = test.service.RangeByUserID(test.session, test.user.UserID, option.SortDesc("createDate"))
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{secondLike.ResponseID, announce.ResponseID, like.ResponseID}, ids(slices.Collect(responses)))

		responses, err = test.service.RangeByUserID(test.session, primitive.NilObjectID)
		require.NoError(t, err)
		require.Empty(t, slices.Collect(responses))
	})

	t.Run("QueryIDOnly", func(t *testing.T) {
		found, err := test.service.QueryIDOnly(test.session, exp.Equal("userId", test.user.UserID), option.SortAsc("createDate"))
		require.NoError(t, err)
		require.Len(t, found, 3)
		require.Equal(t, like.ResponseID, found[0].ID)
		require.Equal(t, secondLike.ResponseID, found[2].ID)
	})

	t.Run("Load and LoadByID", func(t *testing.T) {
		loaded := model.NewResponse()
		require.NoError(t, test.service.Load(test.session, exp.Equal("_id", announce.ResponseID), &loaded))
		require.Equal(t, vocab.ActivityTypeAnnounce, loaded.Type)

		require.NoError(t, test.service.LoadByID(test.session, test.user.UserID, like.ResponseID, &loaded))
		require.Equal(t, "👍", loaded.Content)

		require.True(t, derp.IsNotFound(test.service.LoadByID(test.session, otherUserID, like.ResponseID, &loaded)))
		require.True(t, derp.IsNotFound(test.service.LoadByID(test.session, test.user.UserID, gone.ResponseID, &loaded)))
	})

	t.Run("ObjectLoad returns the empty record with its error", func(t *testing.T) {
		object, err := test.service.ObjectLoad(test.session, exp.Equal("_id", gone.ResponseID))
		require.True(t, derp.IsNotFound(err))
		require.NotNil(t, object)
	})

	t.Run("QueryByUserAndDate pages one User's Responses of one type, newest first", func(t *testing.T) {
		responses, err := test.service.QueryByUserAndDate(test.session, test.user.UserID, vocab.ActivityTypeLike, 1000, 10)
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{secondLike.ResponseID, like.ResponseID}, ids(responses))

		responses, err = test.service.QueryByUserAndDate(test.session, test.user.UserID, vocab.ActivityTypeLike, 1000, 1)
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{secondLike.ResponseID}, ids(responses))

		responses, err = test.service.QueryByUserAndDate(test.session, test.user.UserID, vocab.ActivityTypeLike, 300, 10)
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{like.ResponseID}, ids(responses), "the cutoff itself is left out")

		responses, err = test.service.QueryByUserAndDate(test.session, test.user.UserID, vocab.ActivityTypeLike, 0, 10)
		require.NoError(t, err)
		require.Empty(t, responses)
	})

	t.Run("QueryByObjectAndDate pages the Responses to one object, from every User", func(t *testing.T) {
		responses, err := test.service.QueryByObjectAndDate(test.session, svcbPostURL, vocab.ActivityTypeLike, 1000, 10)
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{otherLike.ResponseID, like.ResponseID}, ids(responses))

		responses, err = test.service.QueryByObjectAndDate(test.session, svcbPostURL, vocab.ActivityTypeLike, 400, 10)
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{like.ResponseID}, ids(responses))

		responses, err = test.service.QueryByObjectAndDate(test.session, "", vocab.ActivityTypeLike, 1000, 10)
		require.NoError(t, err)
		require.Empty(t, responses)
	})

	t.Run("QueryByUserAndObjects", func(t *testing.T) {
		responses, err := test.service.QueryByUserAndObjects(test.session, test.user.UserID, []string{svcbPostURL, "https://example.org/notes/2", "https://example.org/notes/3"})
		require.NoError(t, err)
		require.Len(t, responses, 3)

		// An empty list answers without a query
		for _, objects := range [][]string{nil, {}} {
			responses, err = test.service.QueryByUserAndObjects(svcbFailing(test.session, "Response.Query"), test.user.UserID, objects)
			require.NoError(t, err)
			require.NotNil(t, responses)
			require.Empty(t, responses)
		}
	})

	t.Run("LoadByUserAndObject", func(t *testing.T) {
		loaded := model.NewResponse()
		require.NoError(t, test.service.LoadByUserAndObject(test.session, test.user.UserID, svcbPostURL, vocab.ActivityTypeAnnounce, &loaded))
		require.Equal(t, announce.ResponseID, loaded.ResponseID)

		require.True(t, derp.IsNotFound(test.service.LoadByUserAndObject(test.session, test.user.UserID, svcbPostURL, vocab.ActivityTypeDislike, &loaded)))
		require.True(t, derp.IsNotFound(test.service.LoadByUserAndObject(test.session, test.user.UserID, "https://example.org/notes/3", vocab.ActivityTypeLike, &loaded)))
	})

	t.Run("LoadByActorAndObject", func(t *testing.T) {
		loaded := model.NewResponse()
		require.NoError(t, test.service.LoadByActorAndObject(test.session, "https://example.com/@"+otherUserID.Hex(), svcbPostURL, vocab.ActivityTypeLike, &loaded))
		require.Equal(t, otherLike.ResponseID, loaded.ResponseID)

		require.True(t, derp.IsNotFound(test.service.LoadByActorAndObject(test.session, "", svcbPostURL, vocab.ActivityTypeLike, &loaded)))
	})

	// The pipeline has no test for deleted rows or for type, so it counts both
	t.Run("CountByContent groups every Response to the object by its content", func(t *testing.T) {
		counts, err := test.service.CountByContent(test.session, svcbPostURL, vocab.ActivityTypeLike)
		require.NoError(t, err)
		require.Equal(t, mapof.Int{"👍": 1, "": 1, "🎉": 1}, counts)

		counts, err = test.service.CountByContent(test.session, "https://example.org/notes/3", vocab.ActivityTypeLike)
		require.NoError(t, err)
		require.Equal(t, mapof.Int{"": 1}, counts, "a deleted Response is still counted")

		counts, err = test.service.CountByContent(test.session, "https://example.org/notes/none", vocab.ActivityTypeLike)
		require.NoError(t, err)
		require.Empty(t, counts)
	})

	t.Run("HardDeleteByID removes the row, for its own User only", func(t *testing.T) {
		require.NoError(t, test.service.HardDeleteByID(test.session, otherUserID, like.ResponseID))

		loaded := model.NewResponse()
		require.NoError(t, test.service.LoadByID(test.session, test.user.UserID, like.ResponseID, &loaded))

		require.NoError(t, test.service.HardDeleteByID(test.session, test.user.UserID, like.ResponseID))
		require.True(t, derp.IsNotFound(test.service.LoadByID(test.session, test.user.UserID, like.ResponseID, &loaded)))

		svcbRequireFault(t, test.service.HardDeleteByID(svcbFailing(test.session, "Response.HardDelete"), test.user.UserID, like.ResponseID))
	})
}

// TestResponse_DatabaseErrors pins that each read returns the error its collection returns
func TestResponse_DatabaseErrors(t *testing.T) {

	test := svcbNewResponseTest(t)

	queryFails := svcbFailing(test.session, "Response.Query")
	listFails := svcbFailing(test.session, "Response.Iterator")
	loadFails := svcbFailing(test.session, "Response.Load")

	t.Run("Count", func(t *testing.T) {
		_, err := test.service.Count(svcbFailing(test.session, "Response.Count"), exp.All())
		svcbRequireFault(t, err)
	})

	t.Run("Query still returns an empty slice", func(t *testing.T) {
		responses, err := test.service.Query(queryFails, exp.All())
		svcbRequireFault(t, err)
		require.NotNil(t, responses)
		require.Empty(t, responses)
	})

	t.Run("QueryIDOnly and ObjectQuery", func(t *testing.T) {
		_, err := test.service.QueryIDOnly(queryFails, exp.All())
		svcbRequireFault(t, err)

		result := make([]model.Response, 0)
		svcbRequireFault(t, test.service.ObjectQuery(queryFails, &result, exp.All()))
	})

	t.Run("List, Range, and DeleteByUserID", func(t *testing.T) {
		_, err := test.service.List(listFails, exp.All())
		svcbRequireFault(t, err)

		responses, err := test.service.Range(listFails, exp.All())
		svcbRequireFault(t, err)
		require.Nil(t, responses)

		svcbRequireFault(t, test.service.DeleteByUserID(listFails, test.user.UserID, "test"))
	})

	t.Run("Load", func(t *testing.T) {
		response := model.NewResponse()
		svcbRequireFault(t, test.service.Load(loadFails, exp.All(), &response))
		svcbRequireFault(t, test.service.UnsetResponse(loadFails, &test.user, svcbPostURL, vocab.ActivityTypeLike))
	})

	t.Run("CountByContent needs a MongoDB collection", func(t *testing.T) {
		_, err := test.service.CountByContent(queryFails, svcbPostURL, vocab.ActivityTypeLike)
		require.Error(t, err)
	})
}

// TestResponse_SetResponse pins the whole life of a reaction: set, repeat, switch, and unset
func TestResponse_SetResponse(t *testing.T) {

	test := svcbNewResponseTest(t)
	newsItem := test.feed.saveItem(t, svcbPostURL, 1)
	test.tasks.Reset()

	t.Run("a Like is stored and published to the post's author alone", func(t *testing.T) {
		require.NoError(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))

		require.Equal(t, []string{"Like:"}, test.stored(t))
		require.Equal(t, []string{"Like to " + svcbAuthorURL}, test.published(t))
		require.True(t, test.feed.reload(t, newsItem.NewsItemID).IsLiked())

		responses, err := test.service.QueryByUserAndObject(test.session, test.user.UserID, svcbPostURL)
		require.NoError(t, err)
		require.Equal(t, test.user.ProfileURL, responses[0].Actor)
	})

	t.Run("repeating the Like stores and publishes nothing", func(t *testing.T) {
		require.NoError(t, test.service.SetResponse(svcbFailing(test.session, "Response.Save", "Response.HardDelete"), &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))
		require.Equal(t, []string{"Like:"}, test.stored(t))
		require.Empty(t, test.published(t))
	})

	t.Run("new content replaces the Like, with an Undo of the old one", func(t *testing.T) {
		require.NoError(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeLike, "🎉"))
		require.Equal(t, []string{"Like:🎉"}, test.stored(t))
		require.Equal(t, []string{"Undo to " + svcbAuthorURL, "Like to " + svcbAuthorURL}, test.published(t))
	})

	t.Run("a Dislike displaces the Like", func(t *testing.T) {
		require.NoError(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeDislike, ""))
		require.Equal(t, []string{"Dislike:"}, test.stored(t))
		require.Equal(t, []string{"Undo to " + svcbAuthorURL, "Dislike to " + svcbAuthorURL}, test.published(t))

		stored := test.feed.reload(t, newsItem.NewsItemID)
		require.False(t, stored.IsLiked())
		require.True(t, stored.IsDisliked())
	})

	t.Run("an Announce sits beside the Dislike, and is public", func(t *testing.T) {
		require.NoError(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeAnnounce, ""))
		require.Equal(t, []string{"Announce:", "Dislike:"}, test.stored(t))
		require.Equal(t, []string{"Announce to " + vocab.NamespaceActivityStreamsPublic}, test.published(t))
	})

	t.Run("unsetting a reaction that was never made does nothing", func(t *testing.T) {
		require.NoError(t, test.service.UnsetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeLike))
		require.NoError(t, test.service.UnsetResponse(test.session, &test.user, "https://example.org/notes/none", vocab.ActivityTypeAnnounce))
		require.NoError(t, test.service.UnsetResponse(test.session, &test.user, "", ""))
		require.Equal(t, []string{"Announce:", "Dislike:"}, test.stored(t))
		require.Empty(t, test.published(t))
	})

	t.Run("unsetting the Dislike removes it and publishes an Undo", func(t *testing.T) {
		require.NoError(t, test.service.UnsetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeDislike))
		require.Equal(t, []string{"Announce:"}, test.stored(t))
		require.Equal(t, []string{"Undo to " + svcbAuthorURL}, test.published(t))
		require.False(t, test.feed.reload(t, newsItem.NewsItemID).IsDisliked())
	})

	t.Run("a failed delete while unsetting is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.UnsetResponse(svcbFailing(test.session, "Response.HardDelete"), &test.user, svcbPostURL, vocab.ActivityTypeAnnounce))
		require.Equal(t, []string{"Announce:"}, test.stored(t))
	})

	t.Run("DeleteByUserID removes every Response of the User, with an Undo for each", func(t *testing.T) {
		require.NoError(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))
		test.tasks.Reset()

		require.NoError(t, test.service.DeleteByUserID(test.session, test.user.UserID, "test"))
		require.Empty(t, test.stored(t))

		published := test.published(t)
		slices.Sort(published)
		require.Equal(t, []string{"Undo to " + svcbAuthorURL, "Undo to " + vocab.NamespaceActivityStreamsPublic}, published)
	})
}

// TestResponse_SetResponse_Refusals pins each reason a reaction is refused, and that a refusal stores nothing
func TestResponse_SetResponse_Refusals(t *testing.T) {

	t.Run("a blocked author is refused as Forbidden", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		test.blockAuthor(t)

		err := test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeLike, "")
		require.True(t, derp.IsForbidden(err), "%v", err)
		require.Empty(t, test.stored(t))
		require.Empty(t, test.published(t))
	})

	t.Run("a block is read from the actor when the post names no author", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		test.blockAuthor(t)
		test.documents["https://example.org/activities/1"] = mapof.Any{
			vocab.PropertyID:    "https://example.org/activities/1",
			vocab.PropertyType:  vocab.ActivityTypeCreate,
			vocab.PropertyActor: svcbAuthorURL,
		}

		err := test.service.SetResponse(test.session, &test.user, "https://example.org/activities/1", vocab.ActivityTypeLike, "")
		require.True(t, derp.IsForbidden(err), "%v", err)
	})

	t.Run("another User's block does not apply", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		test.blockAuthor(t)

		other := model.NewUser()
		other.ProfileURL = "https://example.com/@" + other.UserID.Hex()
		require.NoError(t, test.service.SetResponse(test.session, &other, svcbPostURL, vocab.ActivityTypeLike, ""))
	})

	t.Run("a failed rule lookup is returned", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		svcbRequireFault(t, test.service.SetResponse(svcbFailing(test.session, "Rule.Query"), &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))
		require.Empty(t, test.stored(t))
	})

	t.Run("a failed lookup of existing reactions is returned", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		svcbRequireFault(t, test.service.SetResponse(svcbFailing(test.session, "Response.Query"), &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))
	})

	t.Run("a failed removal of the displaced reaction is returned", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		require.NoError(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))

		svcbRequireFault(t, test.service.SetResponse(svcbFailing(test.session, "Response.HardDelete"), &test.user, svcbPostURL, vocab.ActivityTypeDislike, ""))
		require.Equal(t, []string{"Like:"}, test.stored(t))
	})

	t.Run("a failed save is returned", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		svcbRequireFault(t, test.service.SetResponse(svcbFailing(test.session, "Response.Save"), &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))
	})

	t.Run("a type the schema refuses is returned as an error", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		require.Error(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, "Flag", ""))
		require.Error(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, "", ""))
		require.Empty(t, test.stored(t))
	})

	t.Run("a User with no profile URL cannot react", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		user := model.NewUser()
		require.Error(t, test.service.SetResponse(test.session, &user, svcbPostURL, vocab.ActivityTypeLike, ""))
	})

	// A save refused as a duplicate means another server stored the same reaction first
	t.Run("a save that loses to another server succeeds, and publishes nothing", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		conflict := derp.Conflict("service.svcbFaultSession", "Duplicate key")

		require.NoError(t, test.service.SetResponse(svcbFailingWith(test.session, "Response.Save", conflict), &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))
		require.Empty(t, test.stored(t))
		require.Empty(t, test.published(t))
	})

	t.Run("a publish that fails is reported, and the reaction is kept", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		capture := captureReports(t)

		require.NoError(t, test.service.SetResponse(svcbFailing(test.session, "OutboxItem.Save"), &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))
		require.Equal(t, []string{"Like:"}, test.stored(t))
		require.Len(t, capture.reported(), 1)
	})
}

// TestResponse_SetResponse_UniqueIndex pins that the database refuses a second copy of one reaction
func TestResponse_SetResponse_UniqueIndex(t *testing.T) {

	database, session, _ := svcbNewSession(t)
	require.NoError(t, querysync.Response(context.Background(), database))

	userID := primitive.NewObjectID()
	first := newTestResponse(userID, svcbPostURL, vocab.ActivityTypeLike, "")
	second := newTestResponse(userID, svcbPostURL, vocab.ActivityTypeLike, "")

	require.NoError(t, session.Collection("Response").Save(&first, "test"))
	require.True(t, derp.IsConflict(session.Collection("Response").Save(&second, "test")))
}

// TestResponse_Delete pins what a delete leaves behind when its collaborators fail
func TestResponse_Delete(t *testing.T) {

	t.Run("a post with no author sends an Undo to no one", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		test.documents["https://example.org/notes/anonymous"] = mapof.Any{vocab.PropertyID: "https://example.org/notes/anonymous", vocab.PropertyType: vocab.ObjectTypeNote}

		response := newTestResponse(test.user.UserID, "https://example.org/notes/anonymous", vocab.ActivityTypeLike, "")
		response.Actor = test.user.ProfileURL
		require.NoError(t, test.service.Save(test.session, &response, "test"))

		require.NoError(t, test.service.ObjectDelete(test.session, &response, "test"))
		require.Equal(t, []string{"Undo to "}, test.published(t))
	})

	t.Run("a post that no longer loads is reported, and the Response is still removed", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		capture := captureReports(t)

		response := newTestResponse(test.user.UserID, "https://example.org/notes/gone", vocab.ActivityTypeLike, "")
		response.Actor = test.user.ProfileURL
		require.NoError(t, test.service.Save(test.session, &response, "test"))

		require.NoError(t, test.service.Delete(test.session, &response, "test"))
		require.Len(t, capture.reported(), 1)

		count, err := test.service.Count(test.session, exp.Equal("_id", response.ResponseID))
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("a User who no longer exists is reported, and an Announce is still undone", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		capture := captureReports(t)
		strangerID := primitive.NewObjectID()

		response := newTestResponse(strangerID, svcbPostURL, vocab.ActivityTypeAnnounce, "")
		response.Actor = "https://example.com/@" + strangerID.Hex()
		require.NoError(t, test.service.Save(test.session, &response, "test"))

		require.NoError(t, test.service.Delete(test.session, &response, "test"))
		require.Len(t, capture.reported(), 1)
		require.Equal(t, []string{"Undo to " + vocab.NamespaceActivityStreamsPublic}, test.published(t))
	})

	t.Run("an Undo that cannot be published is reported, and the delete succeeds", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		capture := captureReports(t)

		response := newTestResponse(test.user.UserID, svcbPostURL, vocab.ActivityTypeLike, "")
		response.Actor = test.user.ProfileURL
		require.NoError(t, test.service.Save(test.session, &response, "test"))

		require.NoError(t, test.service.Delete(svcbFailing(test.session, "OutboxItem.Save"), &response, "test"))
		require.Len(t, capture.reported(), 1)
	})

	t.Run("a failed NewsItem update is returned after the Response is removed", func(t *testing.T) {
		test := svcbNewResponseTest(t)

		response := newTestResponse(test.user.UserID, svcbPostURL, vocab.ActivityTypeLike, "")
		response.Actor = test.user.ProfileURL
		require.NoError(t, test.service.Save(test.session, &response, "test"))

		svcbRequireFault(t, test.service.Delete(svcbFailing(test.session, "NewsFeed.Query"), &response, "test"))

		count, err := test.service.Count(test.session, exp.Equal("_id", response.ResponseID))
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("deleting a Response that was never stored still publishes its Undo", func(t *testing.T) {
		test := svcbNewResponseTest(t)

		response := newTestResponse(test.user.UserID, svcbPostURL, vocab.ActivityTypeLike, "")
		response.Actor = test.user.ProfileURL

		require.NoError(t, test.service.Delete(test.session, &response, "test"))
		require.Equal(t, []string{"Undo to " + svcbAuthorURL}, test.published(t))
	})

	t.Run("DeleteByUserID returns a failed delete", func(t *testing.T) {
		test := svcbNewResponseTest(t)
		require.NoError(t, test.service.SetResponse(test.session, &test.user, svcbPostURL, vocab.ActivityTypeLike, ""))

		svcbRequireFault(t, test.service.DeleteByUserID(svcbFailing(test.session, "Response.HardDelete"), test.user.UserID, "test"))
		require.Equal(t, []string{"Like:"}, test.stored(t))
	})
}

// TestResponse_ObjectAuthorURL pins who a reaction's target is attributed to, for each shape of target
func TestResponse_ObjectAuthorURL(t *testing.T) {

	test := svcbNewResponseTest(t)
	test.documents["https://example.org/notes/embedded"] = mapof.Any{
		vocab.PropertyID:           "https://example.org/notes/embedded",
		vocab.PropertyAttributedTo: mapof.Any{vocab.PropertyID: svcbAuthorURL, vocab.PropertyType: vocab.ActorTypePerson},
	}
	test.documents["https://example.org/notes/anonymous"] = mapof.Any{vocab.PropertyID: "https://example.org/notes/anonymous"}

	// check compares the author found for one target
	check := func(name string, object string, expected string, expectedReports int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			capture := captureReports(t)
			response := model.Response{Object: object}
			require.Equal(t, expected, test.service.objectAuthorURL(&response))
			require.Len(t, capture.reported(), expectedReports)
		})
	}

	check("an author named by URL", svcbPostURL, svcbAuthorURL, 0)
	check("an embedded author", "https://example.org/notes/embedded", svcbAuthorURL, 0)
	check("a post with no author", "https://example.org/notes/anonymous", "", 0)
	check("a post that does not load is reported", "https://example.org/notes/gone", "", 1)
	check("an empty target is reported", "", "", 1)
}

// FuzzResponse_ValidateReactionTarget checks that only an http or https URL ever reaches the loader
func FuzzResponse_ValidateReactionTarget(f *testing.F) {

	f.Add("https://example.org/notes/1")
	f.Add("http://example.org")
	f.Add("")
	f.Add("not-a-url")
	f.Add("javascript:alert(1)")
	f.Add("ftp://example.org/file")
	f.Add("https://")
	f.Add("https://\xff\xfe")
	f.Add("HTTPS://EXAMPLE.ORG/Notes/1")

	f.Fuzz(func(t *testing.T, url string) {

		loaded := ""
		service := NewResponse()
		service.loadDocument = func(target string) (streams.Document, error) {
			loaded = target
			return streams.NewDocument(mapof.Any{vocab.PropertyID: target}), nil
		}

		document, err := service.validateReactionTarget(url)

		if err != nil {
			require.Empty(t, loaded, "a refused target must never be loaded")
			require.True(t, document.IsNil())
			return
		}

		require.Equal(t, url, loaded)
		lower := strings.ToLower(url)
		require.True(t, strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"), "accepted %q", url)
	})
}

// FuzzResponseIsUnchanged checks that a reaction is unchanged only when one existing Response has its type and content
func FuzzResponseIsUnchanged(f *testing.F) {

	f.Add("Like", "", "Like", "", 1)
	f.Add("Like", "👍", "Like", "🎉", 1)
	f.Add("Like", "", "Dislike", "", 1)
	f.Add("Like", "", "Like", "", 0)
	f.Add("Like", "", "Like", "", 2)
	f.Add("", "\xff", "", "\xff", 1)

	f.Fuzz(func(t *testing.T, existingType string, existingContent string, responseType string, content string, count int) {

		if (count < 0) || (count > 8) {
			return
		}

		existing := make([]model.Response, count)

		for index := range existing {
			existing[index] = model.Response{Type: existingType, Content: existingContent}
		}

		expected := (count == 1) && (existingType == responseType) && (existingContent == content)
		require.Equal(t, expected, responseIsUnchanged(existing, responseType, content))
	})
}

// FuzzResponse_ReactionAudience checks that an Announce is always public and any other reaction reaches only its author
func FuzzResponse_ReactionAudience(f *testing.F) {

	f.Add("Like", "https://example.org/users/author", "https://example.com/@sarah")
	f.Add("Announce", "https://example.org/users/author", "https://example.com/@sarah")
	f.Add("Announce", "", "")
	f.Add("Dislike", "", "https://example.com/@sarah")
	f.Add("\xff", "\xff", "\xff")

	service := Response{}

	f.Fuzz(func(t *testing.T, responseType string, authorURL string, profileURL string) {

		user := model.NewUser()
		user.ProfileURL = profileURL
		response := model.Response{Type: responseType, Object: "https://example.org/notes/1"}
		activity := mapof.Any{}

		service.reactionAudience(&user, &response, activity, authorURL)

		if responseType == vocab.ActivityTypeAnnounce {
			require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic}, activity[vocab.PropertyTo])
			cc, ok := activity[vocab.PropertyCC].([]string)
			require.True(t, ok)
			require.Equal(t, user.ActivityPubFollowersURL(), cc[0])
			require.Equal(t, authorURL != "", slices.Contains(cc[1:], authorURL))
			return
		}

		require.NotContains(t, activity, vocab.PropertyCC)

		if authorURL == "" {
			require.NotContains(t, activity, vocab.PropertyTo)
			return
		}

		require.Equal(t, []string{authorURL}, activity[vocab.PropertyTo])
	})
}
