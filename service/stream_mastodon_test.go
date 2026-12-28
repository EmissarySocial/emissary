package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data/option"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// testStreamService returns a Stream service with just enough wiring to build query criteria.
func testStreamService() *Stream {
	permissionService := NewPermission()
	streamService := NewStream()
	streamService.permissionService = &permissionService
	return &streamService
}

// TestStream_VisibilityCriteria_Owner verifies that a User sees everything in their own outbox, and nothing else
func TestStream_VisibilityCriteria_Owner(t *testing.T) {

	streamService := testStreamService()
	ownerID := primitive.NewObjectID()

	authorization := model.NewAuthorization()
	authorization.UserID = ownerID

	// Owners skip the permission test, but not the outbox flag
	criteria := streamService.visibilityCriteria(authorization, ownerID)
	requireOutboxPredicate(t, criteria)
}

// TestStream_VisibilityCriteria_DomainOwner verifies that a domain owner sees everything in every outbox, and nothing else
func TestStream_VisibilityCriteria_DomainOwner(t *testing.T) {

	streamService := testStreamService()
	ownerID := primitive.NewObjectID()

	authorization := model.NewAuthorization()
	authorization.UserID = primitive.NewObjectID()
	authorization.DomainOwner = true

	// Domain owners skip the permission test, but not the outbox flag
	criteria := streamService.visibilityCriteria(authorization, ownerID)
	requireOutboxPredicate(t, criteria)
}

// TestStream_VisibilityCriteria_OtherUser verifies that another User sees only the outbox Streams their Groups allow
func TestStream_VisibilityCriteria_OtherUser(t *testing.T) {

	streamService := testStreamService()
	ownerID := primitive.NewObjectID()
	callerID := primitive.NewObjectID()
	groupID := primitive.NewObjectID()

	authorization := model.NewAuthorization()
	authorization.UserID = callerID
	authorization.GroupIDs = id.Slice{groupID}

	criteria := streamService.visibilityCriteria(authorization, ownerID)

	// Another authenticated user only sees outbox Streams shared with their groups
	permissions := requireSharedOutboxCriteria(t, criteria)
	require.Contains(t, permissions, model.MagicGroupIDAnonymous)
	require.Contains(t, permissions, model.MagicGroupIDAuthenticated)
	require.Contains(t, permissions, callerID)
	require.Contains(t, permissions, groupID)
	require.NotContains(t, permissions, ownerID)
}

// TestStream_VisibilityCriteria_Anonymous verifies that an anonymous caller sees only public outbox Streams
func TestStream_VisibilityCriteria_Anonymous(t *testing.T) {

	streamService := testStreamService()
	ownerID := primitive.NewObjectID()

	authorization := model.NewAuthorization()

	criteria := streamService.visibilityCriteria(authorization, ownerID)

	// Anonymous callers only see outbox Streams shared with the anonymous group
	permissions := requireSharedOutboxCriteria(t, criteria)
	require.Equal(t, model.Permissions{model.MagicGroupIDAnonymous}, permissions)
}

// TestStream_VisibilityCriteria_NeverReadsTheDates verifies that no caller's criteria names a publish date
func TestStream_VisibilityCriteria_NeverReadsTheDates(t *testing.T) {

	streamService := testStreamService()
	ownerID := primitive.NewObjectID()

	owner := model.NewAuthorization()
	owner.UserID = ownerID

	domainOwner := model.NewAuthorization()
	domainOwner.DomainOwner = true

	for name, authorization := range map[string]model.Authorization{
		"owner":        owner,
		"domain owner": domainOwner,
		"anonymous":    model.NewAuthorization(),
	} {
		for _, predicate := range flattenPredicates(t, streamService.visibilityCriteria(authorization, ownerID)) {
			require.NotEqual(t, "publishDate", predicate.Field, name)
			require.NotEqual(t, "unpublishDate", predicate.Field, name)
		}
	}
}

// TestUserPostsCriteria verifies that a User's posts are the Streams attributed to them
func TestUserPostsCriteria(t *testing.T) {

	ownerID := primitive.NewObjectID()

	predicates := flattenPredicates(t, userPostsCriteria(ownerID))
	require.Len(t, predicates, 1)
	require.Equal(t, "attributedTo.userId", predicates[0].Field)
	require.Equal(t, exp.OperatorEqual, predicates[0].Operator)
	require.Equal(t, ownerID, predicates[0].Value)
}

// requireOutboxPredicate asserts that criteria tests the outbox flag and nothing else
func requireOutboxPredicate(t *testing.T, criteria exp.Expression) {

	t.Helper()

	predicates := flattenPredicates(t, criteria)
	require.Len(t, predicates, 1)
	require.Equal(t, "isOutbox", predicates[0].Field)
	require.Equal(t, exp.OperatorEqual, predicates[0].Operator)
	require.Equal(t, true, predicates[0].Value)
}

// requireSharedOutboxCriteria asserts that criteria tests the outbox flag and then the
// caller's permissions, and returns those permissions
func requireSharedOutboxCriteria(t *testing.T, criteria exp.Expression) model.Permissions {

	t.Helper()

	predicates := flattenPredicates(t, criteria)
	require.Len(t, predicates, 2)

	// The Stream must be in the outbox...
	require.Equal(t, "isOutbox", predicates[0].Field)
	require.Equal(t, exp.OperatorEqual, predicates[0].Operator)
	require.Equal(t, true, predicates[0].Value)

	// ...and shared with the caller
	require.Equal(t, "defaultAllow", predicates[1].Field)
	require.Equal(t, exp.OperatorIn, predicates[1].Operator)

	permissions, ok := predicates[1].Value.(model.Permissions)
	require.True(t, ok, "defaultAllow value should be a model.Permissions slice")

	return permissions
}

// flattenPredicates returns the predicates of a criteria that is one predicate, or an AND of them
func flattenPredicates(t *testing.T, criteria exp.Expression) []exp.Predicate {

	t.Helper()

	if predicate, ok := criteria.(exp.Predicate); ok {
		return []exp.Predicate{predicate}
	}

	andExpression, ok := criteria.(exp.AndExpression)
	require.True(t, ok, "criteria should be an exp.Predicate or an exp.AndExpression")

	result := make([]exp.Predicate, 0, len(andExpression))

	for _, expression := range andExpression {
		predicate, ok := expression.(exp.Predicate)
		require.True(t, ok, "each sub-expression should be an exp.Predicate")
		result = append(result, predicate)
	}

	return result
}

// TestStream_Summaries verifies the count and newest publish date of a User's posts, for each kind of caller
func TestStream_Summaries(t *testing.T) {

	test := newMastodonListTest(t)
	session := svcaWrap(test.session)
	owner := model.Authorization{UserID: test.ownerID}
	anonymous := model.Authorization{}

	tagged := func(names ...string) func(*model.Stream) {
		return func(stream *model.Stream) {
			for _, name := range names {
				stream.Tags = append(stream.Tags, model.Tag{Type: vocab.LinkTypeHashtag, Name: name})
			}
		}
	}

	// A User with no posts has nothing to summarize
	count, newest, err := test.service.SummarizeByUser(session, anonymous, test.ownerID)
	require.NoError(t, err)
	require.Zero(t, count)
	require.Zero(t, newest)

	date, err := test.service.NewestPublicPost(session, test.ownerID)
	require.NoError(t, err)
	require.Zero(t, date)

	test.add(t, "old", func(stream *model.Stream) {
		tagged("Food", "food")(stream)
		stream.PublishDate = 100
	})

	test.add(t, "new", func(stream *model.Stream) {
		tagged("travel")(stream)
		stream.PublishDate = 300
	})

	test.add(t, "private and newest", func(stream *model.Stream) {
		tagged("food")(stream)
		stream.PublishDate = 500
		stream.DefaultAllow = model.NewPermissions()
	})

	test.add(t, "draft", func(stream *model.Stream) {
		tagged("food")(stream)
		stream.PublishDate = 900
		stream.IsOutbox.Set(false)
	})

	test.add(t, "someone else", func(stream *model.Stream) {
		tagged("food")(stream)
		stream.PublishDate = 700
		stream.AttributedTo.UserID = primitive.NewObjectID()
	})

	// check defines one summary, and the count and newest date it must return
	check := func(name string, wantCount int64, wantNewest int64, summarize func() (int64, int64, error)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			count, newest, err := summarize()
			require.NoError(t, err)
			require.Equal(t, wantCount, count)
			require.Equal(t, wantNewest, newest)
		})
	}

	check("a stranger sees the public posts", 2, 300, func() (int64, int64, error) {
		return test.service.SummarizeByUser(session, anonymous, test.ownerID)
	})

	check("the owner sees the private post too, and never the draft", 3, 500, func() (int64, int64, error) {
		return test.service.SummarizeByUser(session, owner, test.ownerID)
	})

	check("a domain owner sees what the owner sees", 3, 500, func() (int64, int64, error) {
		return test.service.SummarizeByUser(session, model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}, test.ownerID)
	})

	check("a hashtag narrows the summary", 1, 100, func() (int64, int64, error) {
		return test.service.SummarizeByUserHashtag(session, anonymous, test.ownerID, []string{"food"})
	})

	check("any spelling in the list matches", 2, 300, func() (int64, int64, error) {
		return test.service.SummarizeByUserHashtag(session, anonymous, test.ownerID, []string{"Food", "travel"})
	})

	check("the owner's hashtag summary counts the private post", 2, 500, func() (int64, int64, error) {
		return test.service.SummarizeByUserHashtag(session, owner, test.ownerID, []string{"food"})
	})

	check("a hashtag nobody used summarizes nothing", 0, 0, func() (int64, int64, error) {
		return test.service.SummarizeByUserHashtag(session, owner, test.ownerID, []string{"nothing"})
	})

	check("an empty list of names summarizes nothing", 0, 0, func() (int64, int64, error) {
		return test.service.SummarizeByUserHashtag(session, owner, test.ownerID, []string{})
	})

	check("a User with no posts summarizes nothing", 0, 0, func() (int64, int64, error) {
		return test.service.SummarizeByUser(session, anonymous, primitive.NewObjectID())
	})

	t.Run("a nil list of names is an error, because MongoDB refuses it", func(t *testing.T) {
		// This looks wrong: a caller with no names gets a database error where an empty summary would do
		count, newest, err := test.service.SummarizeByUserHashtag(session, owner, test.ownerID, nil)
		require.Error(t, err)
		require.Zero(t, count)
		require.Zero(t, newest)
	})

	t.Run("NewestPublicPost ignores private posts and drafts", func(t *testing.T) {
		date, err := test.service.NewestPublicPost(session, test.ownerID)
		require.NoError(t, err)
		require.Equal(t, int64(300), date)
	})

	t.Run("a failed count returns nothing", func(t *testing.T) {
		session.fail("Stream.Count")
		defer session.heal()

		count, newest, err := test.service.SummarizeByUser(session, owner, test.ownerID)
		svcaRequireFault(t, err)
		require.Zero(t, count)
		require.Zero(t, newest)
	})

	t.Run("a failed query returns the count, with no date", func(t *testing.T) {
		session.fail("Stream.Query")
		defer session.heal()

		count, newest, err := test.service.SummarizeByUser(session, owner, test.ownerID)
		svcaRequireFault(t, err)
		require.Equal(t, int64(3), count)
		require.Zero(t, newest)

		date, err := test.service.NewestPublicPost(session, test.ownerID)
		svcaRequireFault(t, err)
		require.Zero(t, date)
	})

	t.Run("posts that vanish between the count and the query leave the count, with no date", func(t *testing.T) {
		session.countAs("Stream", 9)
		defer session.heal()

		count, newest, err := test.service.SummarizeByUser(session, anonymous, primitive.NewObjectID())
		require.NoError(t, err)
		require.Equal(t, int64(9), count)
		require.Zero(t, newest)
	})
}

// TestStream_MastodonLists_OrderAndOptions verifies the sort order of each list, and that options and criteria reach the query
func TestStream_MastodonLists_OrderAndOptions(t *testing.T) {

	test := newMastodonListTest(t)
	session := svcaWrap(test.session)
	owner := model.Authorization{UserID: test.ownerID}
	const parentURL = "https://remote.example/notes/1"

	// post stores one tagged reply in the outbox, with the given create and publish dates
	post := func(label string, createDate int64, publishDate int64) {
		test.add(t, label, func(stream *model.Stream) {
			stream.Tags = append(stream.Tags, model.Tag{Type: vocab.LinkTypeHashtag, Name: "emissary"})
			stream.InReplyTo = parentURL
			stream.CreateDate = createDate
			stream.PublishDate = publishDate
		})
	}

	post("created first, published last", 1000, 30)
	post("created second, published first", 2000, 10)
	post("created last, published second", 3000, 20)

	byCreation := []string{"created last, published second", "created second, published first", "created first, published last"}
	byPublicationDesc := []string{"created first, published last", "created last, published second", "created second, published first"}
	byPublicationAsc := []string{"created second, published first", "created last, published second", "created first, published last"}

	// check defines one list, and the labels it must return in order
	check := func(name string, want []string, query func() ([]model.Stream, error)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			streams, err := query()
			require.NoError(t, err)
			require.Equal(t, want, streamLabels(streams))
		})
	}

	check("QueryByUser is newest creation first", byCreation, func() ([]model.Stream, error) {
		return test.service.QueryByUser(session, owner, test.ownerID, exp.All())
	})

	check("QueryPublic is newest creation first", byCreation, func() ([]model.Stream, error) {
		return test.service.QueryPublic(session, owner, exp.All())
	})

	check("QueryByHashtag is newest publication first", byPublicationDesc, func() ([]model.Stream, error) {
		return test.service.QueryByHashtag(session, owner, []string{"emissary"}, exp.All())
	})

	check("QueryReplies is oldest publication first", byPublicationAsc, func() ([]model.Stream, error) {
		return test.service.QueryReplies(session, owner, parentURL)
	})

	check("QueryByUser honors criteria and options", byCreation[1:2], func() ([]model.Stream, error) {
		return test.service.QueryByUser(session, owner, test.ownerID, exp.LessThan("createDate", 3000), option.MaxRows(1))
	})

	check("QueryPublic honors criteria", byCreation[:1], func() ([]model.Stream, error) {
		return test.service.QueryPublic(session, owner, exp.Equal("publishDate", 20))
	})

	check("QueryByHashtag honors options", byPublicationDesc[:2], func() ([]model.Stream, error) {
		return test.service.QueryByHashtag(session, owner, []string{"emissary", "other"}, exp.All(), option.MaxRows(2))
	})

	check("QueryByHashtag matches the name's exact case", []string{}, func() ([]model.Stream, error) {
		return test.service.QueryByHashtag(session, owner, []string{"Emissary"}, exp.All())
	})

	check("QueryReplies honors options", byPublicationAsc[:1], func() ([]model.Stream, error) {
		return test.service.QueryReplies(session, owner, parentURL, option.MaxRows(1))
	})

	check("QueryReplies finds nothing for another parent", []string{}, func() ([]model.Stream, error) {
		return test.service.QueryReplies(session, owner, parentURL+"/")
	})

	check("QueryReplies finds nothing for an empty parent", []string{}, func() ([]model.Stream, error) {
		return test.service.QueryReplies(session, owner, "")
	})
}
