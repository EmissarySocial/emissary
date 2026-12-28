package model

import (
	"encoding/json"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/tools/datetime"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/delta"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStreamSchema confirms that every Stream field round-trips through its JSON-Schema
func TestStreamSchema(t *testing.T) {

	s := schema.New(StreamSchema())
	stream := NewStream()

	tests := []tableTestItem{
		{"streamId", "000000000000000000000001", nil},
		{"parentId", "000000000000000000000002", nil},
		{"parentIds.0", "000000000000000000000003", nil},
		{"parentIds.2", "000000000000000000000004", nil},
		{"parentIds.3", "000000000000000000000005", nil},
		{"rank", "1234", 1234},
		{"rankAlt", "4321", 4321},
		{"token", "TOKEN", nil},
		{"navigationId", "000000000000000000000006", nil},
		{"templateId", "TEMPLATE", nil},
		{"socialRole", "SOCIAL-ROLE", nil},
		{"stateId", "STATE", nil},

		{"groups.A.0", "000000000000000000000007", nil},
		{"groups.A.1", "000000000000000000000008", nil},
		{"groups.B.0", "000000000000000000000009", nil},
		{"groups.B.1", "00000000000000000000000a", nil},

		{"circles.A.0", "000000000000000000000007", nil},
		{"circles.A.1", "000000000000000000000008", nil},
		{"circles.B.0", "000000000000000000000009", nil},
		{"circles.B.1", "00000000000000000000000a", nil},

		{"products.A.0", "000000000000000000000007", nil},
		{"products.A.1", "000000000000000000000008", nil},
		{"products.B.0", "000000000000000000000009", nil},
		{"products.B.1", "00000000000000000000000a", nil},

		{"url", "https://example/document", nil},
		{"label", "DOC-LABEL", nil},
		{"summary", "DOC-SUMMARY", nil},
		{"parentTemplateId", "PARENT-TMPL", nil},
		{"context", "https://example/context", nil},
		{"icon", "doc-icon", nil}, // icon is a CSS/token name, not a URL
		{"iconUrl", "https://DOC.ICONURL.COM", nil},
		{"hashtags.0", "first-tag", nil},
		{"hashtags.1", "second-tag", nil},

		// tags is an array of objects, so each Tag property is addressed individually. The list
		// grows to fit, which is what lets a caller write tags.1.* before tags.1 exists.
		{"tags.0.type", "Hashtag", nil},
		{"tags.0.name", "first-tag", nil},
		{"tags.1.type", "Mention", nil},
		{"tags.1.name", "bob@server.social", nil},
		{"tags.1.href", "https://server.social/@bob", nil},

		// widgets is an array of StreamWidgets, addressed by index just like tags
		{"widgets.0.streamWidgetId", "00000000000000000000000b", nil},
		{"widgets.0.type", "markdown", nil},
		{"widgets.0.location", "TOP", nil},
		{"widgets.0.label", "Markdown", nil},

		// note: "isPublished" is a read-only virtual field (computed from the outbox flag),
		// and "syndication" is a delta.Slice written as a WHOLE array rather than by element path
		// (see TestStreamSchema_Syndication).  Neither round-trips through this table helper.
		{"attributedTo.name", "DOC-AUTHOR-NAME", nil},
		{"attributedTo.profileUrl", "https://example/author", nil},

		{"inReplyTo", "https://in-reply-to.com", nil},
		{"sharedUrl", "https://example.com/articles/1?page=2", nil},
		{"content.format", "HTML", nil},
		{"content.raw", "TEST_RAWCONTENT", nil},
		{"content.html", "TEST_HTML", nil},

		{"location.name", "The Whiskey-a-Go-Go", nil},
		{"location.formatted", "8901 Sunset Blvd, West Hollywood, CA 90069", nil},

		{"startDate.date", "2021-01-02", nil},
		{"startDate.time", "15:04", nil},
		{"startDate.datetime", "2021-01-02T15:04", nil},
		{"startDate.timezone", "UTC", nil},
		{"startDate.unix", int64(1609542240), nil},

		{"endDate.date", "2021-01-03", nil},
		{"endDate.time", "16:05", nil},
		{"endDate.datetime", "2021-01-03T16:05", nil},
		{"endDate.timezone", "UTC", nil},
		{"endDate.unix", int64(1609542240), nil},

		{"data.ABC", "FIRST VALUE", nil},
		{"data.XYZ", "SECOND VALUE", nil},

		{"publishDate", 12345678, int64(12345678)},
		{"isFeatured", true, nil},
	}

	tableTest_Schema(t, &s, &stream, tests)
}

// TestStreamSchema_Aliases covers the alias properties that map onto shared fields: "name" is an
// alias for Label and "summary" maps to Summary. They share storage, so they must be
// tested in isolation (a single table would have them clobber label/summary).
func TestStreamSchema_Aliases(t *testing.T) {

	s := schema.New(StreamSchema())

	{
		stream := NewStream()
		require.Nil(t, s.Set(&stream, "name", "VIA-NAME"))
		require.Equal(t, "VIA-NAME", stream.Label) // "name" writes through to Label

		got, err := s.Get(&stream, "name")
		require.Nil(t, err)
		require.Equal(t, "VIA-NAME", got)
	}

	{
		stream := NewStream()
		require.Nil(t, s.Set(&stream, "summary", "VIA-SUMMARY"))
		require.Equal(t, "VIA-SUMMARY", stream.Summary) // "summary" writes through to Summary

		got, err := s.Get(&stream, "summary")
		require.Nil(t, err)
		require.Equal(t, "VIA-SUMMARY", got)
	}
}

// TestStreamSchema_ParentTemplateID confirms that templateId and parentTemplateId
// are stored in separate fields, whichever one is written last
func TestStreamSchema_ParentTemplateID(t *testing.T) {

	s := schema.New(StreamSchema())

	// Write the parent's template last, so it would clobber a shared field
	{
		stream := NewStream()
		require.Nil(t, s.Set(&stream, "templateId", "CHILD"))
		require.Nil(t, s.Set(&stream, "parentTemplateId", "PARENT"))

		require.Equal(t, "CHILD", stream.TemplateID)
		require.Equal(t, "PARENT", stream.ParentTemplateID)

		templateID, err := s.Get(&stream, "templateId")
		require.Nil(t, err)
		require.Equal(t, "CHILD", templateID)

		parentTemplateID, err := s.Get(&stream, "parentTemplateId")
		require.Nil(t, err)
		require.Equal(t, "PARENT", parentTemplateID)
	}

	// Write the Stream's own template last, for the same reason
	{
		stream := NewStream()
		require.Nil(t, s.Set(&stream, "parentTemplateId", "PARENT"))
		require.Nil(t, s.Set(&stream, "templateId", "CHILD"))

		require.Equal(t, "CHILD", stream.TemplateID)
		require.Equal(t, "PARENT", stream.ParentTemplateID)
	}
}

// TestStream_GetPointerFieldsAreDistinct confirms that no two StreamSchema properties
// share a field through GetPointer, except for the declared aliases
func TestStream_GetPointerFieldsAreDistinct(t *testing.T) {

	// Each alias names the property whose field it shares
	aliases := map[string]string{
		"name": "label",
	}

	object, isObject := StreamSchema().(schema.Object)
	require.True(t, isObject, "StreamSchema must be a schema.Object")

	stream := NewStream()
	owners := make(map[any]string)

	for _, name := range slices.Sorted(maps.Keys(object.Properties)) {

		// Properties served by a typed getter, such as isPublished, have no pointer
		pointer, ok := stream.GetPointer(name)
		if !ok {
			continue
		}

		// RULE: Map keys must be comparable, so every accessor must return a pointer
		require.Equal(t, reflect.Pointer, reflect.ValueOf(pointer).Kind(), "GetPointer(%q) must return a pointer", name)

		owner := name
		if target, isAlias := aliases[name]; isAlias {
			owner = target
		}

		if previous, exists := owners[pointer]; exists {
			require.Equal(t, previous, owner, "schema properties %q and %q point at the same field", previous, name)
			continue
		}

		owners[pointer] = owner
	}

	// Each alias must point at the field it claims to share
	for alias, target := range aliases {
		aliasPointer, aliasOK := stream.GetPointer(alias)
		targetPointer, targetOK := stream.GetPointer(target)
		require.True(t, aliasOK, "alias %q must have a GetPointer case", alias)
		require.True(t, targetOK, "alias target %q must have a GetPointer case", target)
		require.Equal(t, targetPointer, aliasPointer, "alias %q must point at the same field as %q", alias, target)
	}
}

// TestPermissionSchema confirms that role-to-ID permission maps round-trip through their schema
func TestPermissionSchema(t *testing.T) {

	m := mapof.NewObject[sliceof.String]()
	s := schema.New(permissionSchema())

	table := []tableTestItem{
		{"ABC.0", "12345678901234567890ABCD", nil},
		{"ABC.1", "12345678901234567890ABCD", nil},
		{"XYZ.0", "12345678901234567890ABCD", nil},
		{"XYZ.1", "12345678901234567890ABCD", nil},
	}

	tableTest_Schema(t, &s, &m, table)
}

// TestStream_IsVisibleTo confirms that DefaultAllow decides visibility for a set of permissions
func TestStream_IsVisibleTo(t *testing.T) {

	// A private Group and a signed-in User, used to build viewer permissions below.
	privateGroup := primitive.NewObjectID()
	userID := primitive.NewObjectID()

	// anonymousViewer sees the world with no signature (the /pub/children default).
	anonymousViewer := NewAnonymousPermissions()

	// memberViewer is a signed-in User who belongs to privateGroup. Mirrors how
	// Permission.ParseHTTPSignature builds a viewer: anonymous base + authenticated
	// + the User's own ID + their group memberships.
	memberViewer := append(NewAnonymousPermissions(), MagicGroupIDAuthenticated, userID, privateGroup)

	// RULE: A Stream that allows Anonymous is visible to everyone, including anonymous callers.
	{
		stream := Stream{DefaultAllow: Permissions{MagicGroupIDAnonymous}}
		require.True(t, stream.IsVisibleTo(anonymousViewer), "anonymous-allowed stream must be visible to anonymous caller")
		require.True(t, stream.IsVisibleTo(memberViewer), "anonymous-allowed stream must be visible to members")
	}

	// RULE: A Stream restricted to a Group is HIDDEN from an anonymous caller...
	{
		stream := Stream{DefaultAllow: Permissions{privateGroup}}
		require.False(t, stream.IsVisibleTo(anonymousViewer), "group-restricted stream must be hidden from anonymous caller")

		// ...but VISIBLE to a member of that Group.
		require.True(t, stream.IsVisibleTo(memberViewer), "group-restricted stream must be visible to a member of that group")
	}

	// RULE: A Stream restricted to a Group the viewer does NOT belong to is hidden.
	{
		otherGroup := primitive.NewObjectID()
		stream := Stream{DefaultAllow: Permissions{otherGroup}}
		require.False(t, stream.IsVisibleTo(memberViewer), "stream restricted to a non-member group must be hidden")
	}

	// RULE: A Stream with an empty DefaultAllow is visible to no one (fail closed).
	{
		stream := Stream{DefaultAllow: Permissions{}}
		require.False(t, stream.IsVisibleTo(anonymousViewer), "stream with empty DefaultAllow must be hidden from anonymous caller")
		require.False(t, stream.IsVisibleTo(memberViewer), "stream with empty DefaultAllow must be hidden from members")
	}

	// RULE: An empty viewer permission set sees only... nothing (fail closed).
	{
		stream := Stream{DefaultAllow: Permissions{MagicGroupIDAnonymous}}
		require.False(t, stream.IsVisibleTo(Permissions{}), "empty viewer permissions must not match any stream")
	}
}

// TestStream_JSON confirms that a Stream survives a round-trip through JSON
func TestStream_JSON(t *testing.T) {

	test := func(stream Stream, expected ...string) {
		marshaled, err := json.Marshal(stream)
		marshaledString := string(marshaled)
		require.Nil(t, err)

		for _, value := range expected {
			require.True(t, strings.Contains(marshaledString, value))
		}
	}

	test(Stream{
		StartDate: datetime.DateTime{Time: time.Date(2009, 11, 17, 20, 34, 58, 651387237, time.UTC)},
	}, `"startDate":"2009-11-17T20:34:58.651387237Z"`)

	test(Stream{
		EndDate: datetime.DateTime{Time: time.Date(2009, 11, 17, 20, 34, 58, 651387237, time.UTC)},
	}, `"endDate":"2009-11-17T20:34:58.651387237Z"`)
}

// Stream.Syndication must be a list to the schema package, through its pointer
var _ schema.ArrayGetterSetter = (*delta.Slice[string])(nil)

// TestStreamSchema_Syndication pins how Stream.Syndication is written.  It is a delta.Slice,
// which the schema package reaches through ValueSetter rather than the per-index setters
// that back the other slice fields, so it is written as a whole array and is deliberately
// absent from the element-path table in TestStreamSchema.
func TestStreamSchema_Syndication(t *testing.T) {

	s := schema.New(StreamSchema())

	{ // A whole array is written through ValueSetter -- the shape a multiselect posts
		stream := NewStream()
		posted := sliceof.String{"bandwagon", "spotify"}

		require.NoError(t, s.Set(&stream, "syndication", &posted))
		require.Equal(t, []string{"bandwagon", "spotify"}, stream.Syndication.Value())
		require.Equal(t, []string{"bandwagon", "spotify"}, stream.Syndication.Added())
		require.Empty(t, stream.Syndication.Deleted())
	}

	{ // RULE: The schema's "token" format is enforced, and a rejected value never lands
		stream := NewStream()
		posted := sliceof.String{"not a token"}

		require.Error(t, s.Set(&stream, "syndication", &posted))
		require.Empty(t, stream.Syndication.Value())
	}

	// A single element is NOT addressable by path: delta.Slice implements neither
	// StringSetter nor PointerGetter, so there is nothing for the schema to descend into.
	// Pinned here so that the omission above stays a documented limit rather than a mystery.
	{
		stream := NewStream()
		require.Error(t, s.Set(&stream, "syndication.0", "bandwagon"))
	}
}

// TestStream_RolesToGroupIDs_ZeroAuthorIsNotAnonymous verifies that a Stream with no author does
// not hand its author-gated actions to the entire internet.  MagicGroupIDAnonymous IS the zero
// ObjectID, so mapping the "author" role straight through to an unset AttributedTo.UserID produces
// a Permissions slice that IsAnonymous() reports as true -- turning "only the author may do this"
// into "anyone may do this".  Every Stream created through add-stream carries a real author, so
// this guards an invariant that lives in a different file from the code depending on it.
func TestStream_RolesToGroupIDs_ZeroAuthorIsNotAnonymous(t *testing.T) {

	stream := NewStream()
	require.True(t, stream.AttributedTo.UserID.IsZero(), "a new Stream must start with no author")

	permissions := stream.RolesToGroupIDs(MagicRoleAuthor)

	require.False(t, permissions.IsAnonymous(), "an unset author must never read as anonymous access")
	require.Empty(t, permissions, "an unset author grants nothing at all")
}

// TestStream_RolesToGroupIDs_AuthorIsIncluded verifies that a real author still resolves, so the
// guard above cannot be satisfied by dropping the role entirely
func TestStream_RolesToGroupIDs_AuthorIsIncluded(t *testing.T) {

	author := primitive.NewObjectID()

	stream := NewStream()
	stream.AttributedTo = PersonLink{UserID: author}

	require.Equal(t, Permissions{author}, stream.RolesToGroupIDs(MagicRoleAuthor))
}

// TestStream_ActivityPubUsername pins which tokens may serve as a federated handle: Mastodon's
// username grammar or the actor is rejected, so anything else falls back to the StreamID.
func TestStream_ActivityPubUsername(t *testing.T) {

	stream := NewStream()
	streamID := stream.StreamID.Hex()

	// The default token IS the StreamID, and must come back unchanged
	require.Equal(t, streamID, stream.Token.Value())
	require.Equal(t, streamID, stream.ActivityPubUsername())

	tests := []struct {
		token    string
		expected string
	}{
		{"my-article", "my-article"},
		{"My_Article.2", "My_Article.2"},
		{"a-b.c", "a-b.c"},
		{"a--b", "a--b"},
		{"abc", "abc"},
		{"café", streamID},
		{"-leading", streamID},
		{"trailing-", streamID},
		{"a.", streamID},
		{"with space", streamID},
		{"", streamID},
	}

	for _, test := range tests {
		stream.Token.Set(test.token)
		require.Equal(t, test.expected, stream.ActivityPubUsername(), "token %q", test.token)
	}
}

// TestStream_SharingStatus confirms that SharingStatus names the audience for a single role
func TestStream_SharingStatus(t *testing.T) {

	namedGroup := primitive.NewObjectID()
	namedCircle := primitive.NewObjectID()

	// sharedWith builds a Stream whose "viewer" role is granted to the provided Groups and Circles
	sharedWith := func(groupIDs id.Slice, circleIDs id.Slice) Stream {
		return Stream{
			Groups:  mapof.Object[id.Slice]{"viewer": groupIDs},
			Circles: mapof.Object[id.Slice]{"viewer": circleIDs},
		}
	}

	tests := []struct {
		name     string
		stream   Stream
		expected string
	}{
		{"anonymous", sharedWith(id.Slice{MagicGroupIDAnonymous}, nil), SharingStatusPublic},
		{"authenticated", sharedWith(id.Slice{MagicGroupIDAuthenticated}, nil), SharingStatusAuthenticated},
		{"owners", sharedWith(id.Slice{MagicGroupIDOwners}, nil), SharingStatusOwners},
		{"named group", sharedWith(id.Slice{namedGroup}, nil), SharingStatusCircles},
		{"named circle", sharedWith(nil, id.Slice{namedCircle}), SharingStatusCircles},
		{"nothing at all", sharedWith(nil, nil), SharingStatusOwners},
		{"empty stream", Stream{}, SharingStatusOwners},

		// RULE: Owners always have access, so a Group alongside them still narrows the audience.
		{"owners plus a group", sharedWith(id.Slice{MagicGroupIDOwners, namedGroup}, nil), SharingStatusCircles},

		// RULE: The widest Group wins, because it already includes the narrower ones.
		{"anonymous plus a group", sharedWith(id.Slice{namedGroup, MagicGroupIDAnonymous}, nil), SharingStatusPublic},
		{"authenticated plus a group", sharedWith(id.Slice{namedGroup, MagicGroupIDAuthenticated}, nil), SharingStatusAuthenticated},
	}

	for _, test := range tests {
		require.Equal(t, test.expected, test.stream.SharingStatus("viewer"), test.name)
	}

	// RULE: Roles do not leak.  A public "editor" role says nothing about who can view.
	editorsOnly := Stream{Groups: mapof.Object[id.Slice]{"editor": {MagicGroupIDAnonymous}}}
	require.Equal(t, SharingStatusOwners, editorsOnly.SharingStatus("viewer"), "another role's grant must not count")
	require.Equal(t, SharingStatusPublic, editorsOnly.SharingStatus("editor"), "the named role's grant must count")
}

// TestStream_AcceptsReplies pins which Streams record an inbound reply: public ones whose author
// has not closed replies.  An empty policy is open, so Streams saved before the field existed still accept replies.
func TestStream_AcceptsReplies(t *testing.T) {

	public := Permissions{MagicGroupIDAnonymous}
	private := Permissions{MagicGroupIDAuthenticated}

	table := []struct {
		policy   string
		allow    Permissions
		expected bool
	}{
		{"", public, true},
		{ReplyPolicyEveryone, public, true},
		{ReplyPolicyNobody, public, false},
		{"", private, false},
		{ReplyPolicyEveryone, private, false},
	}

	for _, row := range table {
		stream := NewStream()
		stream.ReplyPolicy = row.policy
		stream.DefaultAllow = row.allow
		require.Equal(t, row.expected, stream.AcceptsReplies(), "policy=%q allow=%v", row.policy, row.allow)
	}
}

// TestStream_ReplyPolicySchema pins that a form can write replyPolicy, and only its known values
func TestStream_ReplyPolicySchema(t *testing.T) {

	stream := NewStream()
	s := schema.New(StreamSchema())

	require.Nil(t, s.Set(&stream, "replyPolicy", ReplyPolicyNobody))
	require.Equal(t, ReplyPolicyNobody, stream.ReplyPolicy)

	require.NotNil(t, s.Set(&stream, "replyPolicy", "sometimes"), "an unknown policy is refused")
	require.Equal(t, ReplyPolicyNobody, stream.ReplyPolicy)
}

// TestStream_RefusesReplies pins the refusal the inbox acts on: a public Stream with closed replies refuses
// every reply, and a private Stream refuses nothing, because it records no replies at all.
func TestStream_RefusesReplies(t *testing.T) {

	stream := NewStream()
	stream.DefaultAllow = Permissions{MagicGroupIDAnonymous}

	// Open: nothing is refused
	require.False(t, stream.RefusesReplies())

	// Closed: everything is refused
	stream.ReplyPolicy = ReplyPolicyNobody
	require.True(t, stream.RefusesReplies())

	// Private: nothing is refused, even with replies closed
	stream.DefaultAllow = Permissions{MagicGroupIDAuthenticated}
	require.False(t, stream.RefusesReplies())
}

// TestStream_InteractionPolicyJSONLD pins the published policy: Public when open, and only the author when
// closed or private, never an empty list (which JSON-LD reads as Public).  Mentions are not approved.
// canQuote always publishes the same list as canReply, and no other sub-policy or key is published.
func TestStream_InteractionPolicyJSONLD(t *testing.T) {

	// requirePolicy asserts that canReply and canQuote each approve exactly the expected actors
	requirePolicy := func(stream Stream, expected []string, message string) {
		t.Helper()

		policy := stream.InteractionPolicyJSONLD()
		require.ElementsMatch(t, []string{vocab.PropertyCanReply, vocab.PropertyCanQuote}, policy.Keys(), message)

		for _, permission := range []string{vocab.PropertyCanReply, vocab.PropertyCanQuote} {
			subPolicy := policy.GetMap(permission)
			require.Equal(t, mapof.Any{vocab.PropertyAutomaticApproval: expected}, subPolicy, "%s: %s", message, permission)
		}
	}

	stream := NewStream()
	stream.DefaultAllow = Permissions{MagicGroupIDAnonymous}
	stream.AttributedTo = PersonLink{ProfileURL: "https://local.example/@author"}
	stream.Tags = TagList{{Type: vocab.LinkTypeMention, Name: "a@remote.example", Href: "https://remote.example/users/a"}}
	requirePolicy(stream, []string{vocab.NamespaceActivityStreamsPublic}, "an open Stream")

	stream.ReplyPolicy = ReplyPolicyNobody
	requirePolicy(stream, []string{"https://local.example/@author"}, "a closed Stream")

	stream.ReplyPolicy = ""
	stream.DefaultAllow = Permissions{MagicGroupIDAuthenticated}
	requirePolicy(stream, []string{"https://local.example/@author"}, "a private Stream accepts no replies")
}

// TestStream_AllowReplies pins the virtual "allowReplies" toggle: it reads TRUE unless replies are closed,
// including for a Stream saved before the policy existed, and writes the matching ReplyPolicy
func TestStream_AllowReplies(t *testing.T) {

	stream := NewStream()
	s := schema.New(StreamSchema())

	value, err := s.Get(&stream, "allowReplies")
	require.Nil(t, err)
	require.Equal(t, true, value, "an empty policy is open")

	require.Nil(t, s.Set(&stream, "allowReplies", false))
	require.Equal(t, ReplyPolicyNobody, stream.ReplyPolicy)

	value, err = s.Get(&stream, "allowReplies")
	require.Nil(t, err)
	require.Equal(t, false, value)

	// A toggle posts strings
	require.Nil(t, s.Set(&stream, "allowReplies", "true"))
	require.Equal(t, ReplyPolicyEveryone, stream.ReplyPolicy)
}

// TestStream_AcceptsQuotes pins that a Stream approves quotes exactly when it accepts replies (FEP-044f's canQuote)
func TestStream_AcceptsQuotes(t *testing.T) {

	public := Permissions{MagicGroupIDAnonymous}
	private := Permissions{MagicGroupIDAuthenticated}

	table := []struct {
		policy   string
		allow    Permissions
		expected bool
	}{
		{"", public, true},
		{ReplyPolicyEveryone, public, true},
		{ReplyPolicyNobody, public, false},
		{"", private, false},
		{ReplyPolicyEveryone, private, false},
		{ReplyPolicyNobody, private, false},
		{"", nil, false},
	}

	for _, row := range table {
		stream := NewStream()
		stream.ReplyPolicy = row.policy
		stream.DefaultAllow = row.allow
		require.Equal(t, row.expected, stream.AcceptsQuotes(), "policy=%q allow=%v", row.policy, row.allow)
		require.Equal(t, stream.AcceptsReplies(), stream.AcceptsQuotes(), "policy=%q allow=%v: quote and reply rules must agree", row.policy, row.allow)
	}
}

// TestStream_ActivityPubQuoteAuthorizationURL pins the QuoteAuthorization route that the Accept's result names
func TestStream_ActivityPubQuoteAuthorizationURL(t *testing.T) {

	stream := NewStream()
	stream.URL = "https://local.example/my-post"
	collectionItemID := primitive.NewObjectID()

	require.Equal(t, "https://local.example/my-post/pub/quoteAuthorization/"+collectionItemID.Hex(), stream.ActivityPubQuoteAuthorizationURL(collectionItemID))
}

// TestStream_QuoteAuthorizationJSONLD pins every field that Mastodon's verify_quote_service.rb checks,
// and the @context that declares the QuoteAuthorization type and the gts: terms it uses
func TestStream_QuoteAuthorizationJSONLD(t *testing.T) {

	stream := NewStream()
	stream.URL = "https://local.example/my-post"
	stream.AttributedTo = PersonLink{ProfileURL: "https://local.example/@author"}

	quote := NewCollectionItem()
	quote.CollectionType = CollectionTypeQuotes
	quote.URI = "https://remote.example/notes/1"

	authorization := stream.QuoteAuthorizationJSONLD(quote)

	require.Equal(t, sliceof.Any{vocab.ContextTypeActivityStreams, vocab.ContextTypeQuotePosts, vocab.ContextTypeGoToSocial}, authorization[vocab.AtContext])
	require.Equal(t, "https://local.example/my-post/pub/quoteAuthorization/"+quote.CollectionItemID.Hex(), authorization.GetString(vocab.PropertyID))
	require.Equal(t, vocab.ObjectTypeQuoteAuthorization, authorization.GetString(vocab.PropertyType))
	require.Equal(t, "https://local.example/@author", authorization.GetString(vocab.PropertyAttributedTo))
	require.Equal(t, "https://remote.example/notes/1", authorization.GetString(vocab.PropertyInteractingObject))
	require.Equal(t, "https://local.example/my-post", authorization.GetString(vocab.PropertyInteractionTarget))
	require.Len(t, authorization, 6, "no other field is published")

	// The id must share a host with attributedTo, or Mastodon refuses the authorization
	require.True(t, strings.HasPrefix(authorization.GetString(vocab.PropertyID), "https://local.example/"))

	// Every term the document uses is declared by its @context
	require.Contains(t, vocab.ContextTypeQuotePosts, vocab.ObjectTypeQuoteAuthorization)
	require.Contains(t, vocab.ContextTypeGoToSocial, vocab.PropertyInteractingObject)
	require.Contains(t, vocab.ContextTypeGoToSocial, vocab.PropertyInteractionTarget)

	// The document survives JSON encoding with its type intact
	encoded, err := json.Marshal(authorization)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"type":"QuoteAuthorization"`)
}

// TestStream_QuoteAuthorizationJSONLD_EachQuoteIsDistinct pins that two quotes of one Stream get two
// different authorizations, because Mastodon checks interactingObject against the quote it holds
func TestStream_QuoteAuthorizationJSONLD_EachQuoteIsDistinct(t *testing.T) {

	stream := NewStream()
	stream.URL = "https://local.example/my-post"

	first := NewCollectionItem()
	first.URI = "https://remote.example/notes/1"

	second := NewCollectionItem()
	second.URI = "https://remote.example/notes/2"

	firstAuthorization := stream.QuoteAuthorizationJSONLD(first)
	secondAuthorization := stream.QuoteAuthorizationJSONLD(second)

	require.NotEqual(t, firstAuthorization.GetString(vocab.PropertyID), secondAuthorization.GetString(vocab.PropertyID))
	require.NotEqual(t, firstAuthorization.GetString(vocab.PropertyInteractingObject), secondAuthorization.GetString(vocab.PropertyInteractingObject))
}

// TestStreamToot_EditedAt confirms edited_at is sent only for a Stream its author has edited
func TestStreamToot_EditedAt(t *testing.T) {

	stream := NewStream()
	stream.PublishDate = time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC).Unix()

	require.Empty(t, stream.Toot("https://example.com").EditedAt, "an unedited post carries no edited_at")

	stream.EditDate = time.Date(2026, 11, 12, 15, 30, 0, 0, time.UTC).Unix()
	status := stream.Toot("https://example.com")

	require.Equal(t, MastodonDate(time.Unix(stream.EditDate, 0)), status.EditedAt)
	require.Equal(t, MastodonDate(time.Unix(stream.PublishDate, 0)), status.CreatedAt, "editing does not move created_at")
}

// TestNewStream confirms a new Stream has a fresh ID, a token equal to it, and empty, non-nil collections.
func TestNewStream(t *testing.T) {

	first := NewStream()
	second := NewStream()

	require.False(t, first.StreamID.IsZero())
	require.NotEqual(t, first.StreamID, second.StreamID)
	require.Equal(t, first.StreamID.Hex(), first.Token.Value())
	require.Equal(t, "default", first.StateID.Value())
	require.Equal(t, "default", first.State())
	require.True(t, first.ParentID.IsZero())
	require.False(t, first.HasParent())

	require.NotNil(t, first.ParentIDs)
	require.NotNil(t, first.Groups)
	require.NotNil(t, first.Circles)
	require.NotNil(t, first.Products)
	require.NotNil(t, first.DefaultAllow)
	require.NotNil(t, first.PrivilegeIDs)
	require.NotNil(t, first.Widgets)
	require.NotNil(t, first.Data)
	require.NotNil(t, first.Hashtags)
	require.NotNil(t, first.Tags)
	require.Empty(t, first.ParentIDs)
	require.Empty(t, first.DefaultAllow)
	require.Empty(t, first.Widgets)
	require.Empty(t, first.Data)

	// Nothing about a new Stream is a pending change
	require.False(t, first.StateID.IsChanged())
	require.False(t, first.Token.IsChanged())

	// A new Stream is private, unpublished, and has no privileges
	require.False(t, first.IsPublic())
	require.False(t, first.IsPublished())
	require.False(t, first.HasPrivileges())

	widgets := NewStreamWidgets()
	require.NotNil(t, widgets)
	require.Empty(t, widgets)
}

// TestStream_SimpleAccessors confirms the accessors that return one field unchanged.
func TestStream_SimpleAccessors(t *testing.T) {

	stream := Stream{
		StreamID:   objectID("0123456789abcdef01234567"),
		Label:      "A Label",
		URL:        "https://local.example/0123456789abcdef01234567",
		SocialRole: "Article",
		Rank:       42,
	}

	require.Equal(t, "0123456789abcdef01234567", stream.ID())
	require.Equal(t, "A Label", stream.Name())
	require.Equal(t, "https://local.example/0123456789abcdef01234567", stream.Permalink())
	require.Equal(t, "https://local.example/0123456789abcdef01234567", stream.ActivityPubURL())
	require.Equal(t, "Article", stream.ActivityPubType())
	require.Equal(t, int64(42), stream.GetRank())

	zero := Stream{}
	require.Equal(t, "000000000000000000000000", zero.ID())
	require.Empty(t, zero.Name())
	require.Empty(t, zero.Permalink())
	require.Empty(t, zero.ActivityPubType())
	require.Zero(t, zero.GetRank())
	require.Empty(t, zero.State())

	require.Equal(t, int64(-7), Stream{Rank: -7}.GetRank())
}

// TestStream_SummaryOrContent confirms the summary wins and the HTML content is the fallback.
func TestStream_SummaryOrContent(t *testing.T) {

	require.Equal(t, "A summary", Stream{Summary: "A summary", Content: Content{HTML: "<p>body</p>"}}.SummaryOrContent())
	require.Equal(t, "<p>body</p>", Stream{Content: Content{HTML: "<p>body</p>", Raw: "body"}}.SummaryOrContent())
	require.Empty(t, Stream{Content: Content{Raw: "raw only"}}.SummaryOrContent(), "raw content is never used")
	require.Empty(t, Stream{}.SummaryOrContent())

	// A summary of whitespace is not empty, so it still wins
	require.Equal(t, " ", Stream{Summary: " ", Content: Content{HTML: "<p>body</p>"}}.SummaryOrContent())
}

// TestStream_Widgets confirms widgets are found by location and by ID, with empty results for no match.
func TestStream_Widgets(t *testing.T) {

	top1 := NewStreamWidget("links", "First", "TOP")
	bottom := NewStreamWidget("links", "Second", "BOTTOM")
	top2 := NewStreamWidget("search", "Third", "TOP")

	stream := NewStream()
	stream.Widgets = append(stream.Widgets, top1, bottom, top2)

	require.Equal(t, []StreamWidget{top1, top2}, stream.WidgetsByLocation("TOP"))
	require.Equal(t, []StreamWidget{bottom}, stream.WidgetsByLocation("BOTTOM"))
	require.Empty(t, stream.WidgetsByLocation("LEFT"))
	require.Empty(t, stream.WidgetsByLocation("top"), "locations are case-sensitive")
	require.Empty(t, stream.WidgetsByLocation(""))
	require.Empty(t, Stream{}.WidgetsByLocation("TOP"), "a nil widget list is safe")

	require.Equal(t, bottom, stream.WidgetByID(bottom.StreamWidgetID))
	require.Equal(t, top2, stream.WidgetByID(top2.StreamWidgetID))
	require.Equal(t, StreamWidget{}, stream.WidgetByID(primitive.NewObjectID()))
	require.Equal(t, StreamWidget{}, stream.WidgetByID(primitive.NilObjectID))
	require.Equal(t, StreamWidget{}, Stream{}.WidgetByID(top1.StreamWidgetID), "a nil widget list is safe")

	// When two widgets share an ID, the first one wins
	duplicate := StreamWidget{StreamWidgetID: top1.StreamWidgetID, Label: "Duplicate"}
	stream.Widgets = append(stream.Widgets, duplicate)
	require.Equal(t, "First", stream.WidgetByID(top1.StreamWidgetID).Label)
}

// TestStream_GetSort confirms each sortable field returns its own type, and unknown fields return int 0.
func TestStream_GetSort(t *testing.T) {

	stream := Stream{PublishDate: 1_700_000_000, Label: "A Label", Rank: 42}

	require.Equal(t, int64(1_700_000_000), stream.GetSort("publishDate"))
	require.Equal(t, "A Label", stream.GetSort("label"))
	require.Equal(t, 42, stream.GetSort("rank"))

	for _, fieldName := range []string{"", "PublishDate", "Label", "RANK", "rankAlt", "createDate", "unknown"} {
		require.Equal(t, 0, stream.GetSort(fieldName), "field %q", fieldName)
	}
}

// TestStream_SetState confirms a new state is a pending change until MarkSaved makes it the baseline.
func TestStream_SetState(t *testing.T) {

	stream := NewStream()

	stream.SetState("published")
	require.Equal(t, "published", stream.State())
	require.True(t, stream.StateID.IsChanged())
	require.Equal(t, "default", stream.StateID.Original())

	// Setting the original value back is not a change
	stream.SetState("default")
	require.False(t, stream.StateID.IsChanged())

	// An empty state is accepted as written
	stream.SetState("")
	require.Empty(t, stream.State())
	require.True(t, stream.StateID.IsChanged())
}

// TestStream_MarkSaved_EveryTrackedField confirms every change-tracked field takes its current value as the new baseline.
func TestStream_MarkSaved_EveryTrackedField(t *testing.T) {

	stream := NewStream()
	stream.SetState("published")
	stream.Token.Set("my-token")
	stream.IsOutbox.Set(true)
	stream.Fingerprint.Set("abc123")
	stream.Syndication.Set([]string{"bluesky"})

	require.True(t, stream.StateID.IsChanged())
	require.True(t, stream.Token.IsChanged())
	require.True(t, stream.IsOutbox.IsChanged())
	require.True(t, stream.Fingerprint.IsChanged())
	require.True(t, stream.Syndication.IsChanged())

	stream.MarkSaved()

	require.False(t, stream.StateID.IsChanged())
	require.False(t, stream.Token.IsChanged())
	require.False(t, stream.IsOutbox.IsChanged())
	require.False(t, stream.Fingerprint.IsChanged())
	require.False(t, stream.Syndication.IsChanged())

	// The values themselves are kept
	require.Equal(t, "published", stream.State())
	require.Equal(t, "my-token", stream.Token.Value())
	require.True(t, stream.IsOutbox.Value())
	require.Equal(t, "abc123", stream.Fingerprint.Value())
	require.Equal(t, []string{"bluesky"}, stream.Syndication.Value())

	// The zero value is safe to mark
	zero := Stream{}
	require.NotPanics(t, zero.MarkSaved)
}

// TestStream_IsAuthor confirms only the attributed User is the author, and a zero ID never is.
func TestStream_IsAuthor(t *testing.T) {

	authorID := primitive.NewObjectID()
	stream := Stream{AttributedTo: PersonLink{UserID: authorID}}

	require.True(t, stream.IsAuthor(authorID))
	require.False(t, stream.IsAuthor(primitive.NewObjectID()))
	require.False(t, stream.IsAuthor(primitive.NilObjectID))
	require.False(t, Stream{}.IsAuthor(primitive.NilObjectID), "a zero ID never matches, even a zero author")
}

// TestStream_IsMyself confirms a Stream is never "myself", whoever asks.
func TestStream_IsMyself(t *testing.T) {

	authorID := primitive.NewObjectID()
	stream := Stream{StreamID: authorID, AttributedTo: PersonLink{UserID: authorID}}

	require.False(t, stream.IsMyself(authorID))
	require.False(t, stream.IsMyself(primitive.NilObjectID))
	require.False(t, Stream{}.IsMyself(primitive.NilObjectID))
}

// TestStream_RolesToGroupIDs confirms custom roles read the Groups map, and a magic public role short-circuits.
func TestStream_RolesToGroupIDs(t *testing.T) {

	authorID := primitive.NewObjectID()
	editor1 := primitive.NewObjectID()
	editor2 := primitive.NewObjectID()
	viewer := primitive.NewObjectID()

	stream := NewStream()
	stream.AttributedTo = PersonLink{UserID: authorID}
	stream.Groups["editor"] = id.Slice{editor1, editor2}
	stream.Groups["viewer"] = id.Slice{viewer}

	require.Empty(t, stream.RolesToGroupIDs())
	require.Equal(t, Permissions{editor1, editor2}, stream.RolesToGroupIDs("editor"))
	require.Equal(t, Permissions{viewer, authorID, editor1, editor2}, stream.RolesToGroupIDs("viewer", MagicRoleAuthor, "editor"))
	require.Empty(t, stream.RolesToGroupIDs("unknown", "", "Editor"))

	// Roles the Stream does not interpret fall through to the Groups map, where they match nothing
	require.Empty(t, stream.RolesToGroupIDs(MagicRoleOwner, MagicRoleMyself))

	// The same role twice lists its groups twice
	require.Equal(t, Permissions{viewer, viewer}, stream.RolesToGroupIDs("viewer", "viewer"))

	// "anonymous" and "authenticated" replace everything gathered so far, and stop the scan
	require.Equal(t, Permissions{MagicGroupIDAnonymous}, stream.RolesToGroupIDs(MagicRoleAnonymous))
	require.Equal(t, Permissions{MagicGroupIDAnonymous}, stream.RolesToGroupIDs("editor", MagicRoleAnonymous, "viewer"))
	require.Equal(t, Permissions{MagicGroupIDAuthenticated}, stream.RolesToGroupIDs(MagicRoleAuthenticated))
	require.Equal(t, Permissions{MagicGroupIDAuthenticated}, stream.RolesToGroupIDs("editor", MagicRoleAuthenticated, MagicRoleAnonymous))
	require.Equal(t, Permissions{MagicGroupIDAnonymous}, stream.RolesToGroupIDs(MagicRoleAnonymous, MagicRoleAuthenticated))

	// A Stream with a nil Groups map is safe to read
	require.Empty(t, Stream{}.RolesToGroupIDs("editor"))
}

// TestStream_RolesToPrivilegeIDs confirms each role contributes its circles first, then its products.
func TestStream_RolesToPrivilegeIDs(t *testing.T) {

	circle1 := primitive.NewObjectID()
	circle2 := primitive.NewObjectID()
	product1 := primitive.NewObjectID()
	product2 := primitive.NewObjectID()

	stream := NewStream()
	stream.Circles["viewer"] = id.Slice{circle1}
	stream.Circles["editor"] = id.Slice{circle2}
	stream.Products["viewer"] = id.Slice{product1}
	stream.Products["subscriber"] = id.Slice{product2}

	require.Empty(t, stream.RolesToPrivilegeIDs())
	require.Equal(t, Permissions{circle1, product1}, stream.RolesToPrivilegeIDs("viewer"))
	require.Equal(t, Permissions{circle2}, stream.RolesToPrivilegeIDs("editor"))
	require.Equal(t, Permissions{product2}, stream.RolesToPrivilegeIDs("subscriber"))
	require.Equal(t, Permissions{product2, circle1, product1}, stream.RolesToPrivilegeIDs("subscriber", "viewer"))
	require.Empty(t, stream.RolesToPrivilegeIDs("unknown", "", MagicRoleAnonymous, MagicRoleAuthor))

	// A Stream with nil maps is safe to read
	require.Empty(t, Stream{}.RolesToPrivilegeIDs("viewer"))
}

// TestStream_IsPublic confirms a Stream is public exactly when the anonymous group may view it.
func TestStream_IsPublic(t *testing.T) {

	require.False(t, Stream{}.IsPublic())
	require.False(t, Stream{DefaultAllow: Permissions{}}.IsPublic())
	require.False(t, Stream{DefaultAllow: Permissions{MagicGroupIDAuthenticated, MagicGroupIDOwners, primitive.NewObjectID()}}.IsPublic())
	require.True(t, Stream{DefaultAllow: Permissions{MagicGroupIDAnonymous}}.IsPublic())
	require.True(t, Stream{DefaultAllow: Permissions{primitive.NewObjectID(), MagicGroupIDAnonymous}}.IsPublic())

	// The anonymous group IS the zero ObjectID, so an unset ID in the list makes the Stream public
	require.True(t, Stream{DefaultAllow: Permissions{primitive.NilObjectID}}.IsPublic())
}

// TestStream_HasPrivileges confirms any key in Circles or Products counts, even one with no IDs.
func TestStream_HasPrivileges(t *testing.T) {

	require.False(t, Stream{}.HasPrivileges())
	require.False(t, NewStream().HasPrivileges())

	// Groups alone are not privileges
	withGroups := NewStream()
	withGroups.Groups["viewer"] = id.Slice{primitive.NewObjectID()}
	require.False(t, withGroups.HasPrivileges())

	withCircles := NewStream()
	withCircles.Circles["viewer"] = id.Slice{primitive.NewObjectID()}
	require.True(t, withCircles.HasPrivileges())

	withProducts := NewStream()
	withProducts.Products["viewer"] = id.Slice{primitive.NewObjectID()}
	require.True(t, withProducts.HasPrivileges())

	// The check counts map keys, so a role with an empty list still reports privileges
	emptyRole := NewStream()
	emptyRole.Circles["viewer"] = id.Slice{}
	require.True(t, emptyRole.HasPrivileges())
}

// TestStream_FlattenedIDs confirms ProductIDs, GroupIDs and CircleIDs gather every ID across all roles.
func TestStream_FlattenedIDs(t *testing.T) {

	id1 := primitive.NewObjectID()
	id2 := primitive.NewObjectID()
	id3 := primitive.NewObjectID()

	stream := NewStream()
	stream.Groups["editor"] = id.Slice{id1, id2}
	stream.Groups["viewer"] = id.Slice{id2, id3}
	stream.Circles["viewer"] = id.Slice{id1}
	stream.Products["subscriber"] = id.Slice{id3}
	stream.Products["empty"] = id.Slice{}

	// Map order is random, and an ID under two roles is listed twice
	require.ElementsMatch(t, id.Slice{id1, id2, id2, id3}, stream.GroupIDs())
	require.Equal(t, id.Slice{id1}, stream.CircleIDs())
	require.Equal(t, id.Slice{id3}, stream.ProductIDs())

	// Empty and nil maps both yield an empty, non-nil slice
	for _, empty := range []Stream{{}, NewStream()} {
		require.Equal(t, id.Slice{}, empty.GroupIDs())
		require.Equal(t, id.Slice{}, empty.CircleIDs())
		require.Equal(t, id.Slice{}, empty.ProductIDs())
	}
}

// TestStream_ActivityPubURLs confirms every collection URL is the Stream URL plus a fixed suffix.
func TestStream_ActivityPubURLs(t *testing.T) {

	stream := Stream{URL: "https://local.example/my-stream"}

	require.Equal(t, "https://local.example/my-stream/pub/inbox", stream.ActivityPubInboxURL())
	require.Equal(t, "https://local.example/my-stream/pub/outbox", stream.ActivityPubOutboxURL())
	require.Equal(t, "https://local.example/my-stream/pub/followers", stream.ActivityPubFollowersURL())
	require.Equal(t, "https://local.example/my-stream/pub/shared", stream.ActivityPubAnnouncedURL())
	require.Equal(t, "https://local.example/my-stream/pub/replies", stream.ActivityPubRepliesURL())
	require.Equal(t, "https://local.example/my-stream/pub/children", stream.ActivityPubChildrenURL())
	require.Equal(t, "https://local.example/my-stream/pub/likes", stream.ActivityPubLikesURL())
	require.Equal(t, "https://local.example/my-stream/pub/dislikes", stream.ActivityPubDislikesURL())
	require.Equal(t, "https://local.example/my-stream/pub/shares", stream.ActivityPubSharesURL())
	require.Equal(t, "https://local.example/my-stream/pub/quoteAuthorization/000000000000000000000000", stream.ActivityPubQuoteAuthorizationURL(primitive.NilObjectID))

	// A Stream with no URL yields root-relative paths, not empty strings
	zero := Stream{}
	require.Equal(t, "/pub/inbox", zero.ActivityPubInboxURL())
	require.Equal(t, "/pub/outbox", zero.ActivityPubOutboxURL())
	require.Equal(t, "/pub/followers", zero.ActivityPubFollowersURL())
	require.Equal(t, "/pub/replies", zero.ActivityPubRepliesURL())

	// The URL is used as written, so a trailing slash doubles up
	require.Equal(t, "https://local.example/s//pub/likes", Stream{URL: "https://local.example/s/"}.ActivityPubLikesURL())
}

// TestStream_ActivityPubResponses confirms Like and Dislike have their own collections and all else is "shares".
func TestStream_ActivityPubResponses(t *testing.T) {

	stream := Stream{URL: "https://local.example/s"}

	require.Equal(t, "https://local.example/s/pub/likes", stream.ActivityPubResponses(vocab.ActivityTypeLike))
	require.Equal(t, "https://local.example/s/pub/dislikes", stream.ActivityPubResponses(vocab.ActivityTypeDislike))
	require.Equal(t, "https://local.example/s/pub/shares", stream.ActivityPubResponses(vocab.ActivityTypeAnnounce))

	for _, responseType := range []string{"", "like", "LIKE", "EmojiReact", "Follow"} {
		require.Equal(t, "https://local.example/s/pub/shares", stream.ActivityPubResponses(responseType), "type %q", responseType)
	}
}

// FuzzStream_ActivityPubUsername confirms the handle is always the token, when it is safe, or the hex ID.
func FuzzStream_ActivityPubUsername(f *testing.F) {

	f.Add("my-stream")
	f.Add("")
	f.Add("with space")
	f.Add("trailing-")
	f.Add(".leading")
	f.Add("a..b")
	f.Add("ünïcode")
	f.Add("\xff\xfe")
	f.Add("user@example.com")
	f.Add("line\nbreak")

	f.Fuzz(func(t *testing.T, token string) {

		stream := Stream{StreamID: objectID("0123456789abcdef01234567"), Token: delta.NewString(token)}
		username := stream.ActivityPubUsername()

		if (username != token) && (username != "0123456789abcdef01234567") {
			t.Fatalf("ActivityPubUsername(%q) = %q, which is neither the token nor the ID", token, username)
		}

		// Whatever comes back is plain ASCII with no separators at either end
		for _, char := range username {
			isSafe := (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '_' || char == '.' || char == '-'

			if !isSafe {
				t.Fatalf("ActivityPubUsername(%q) = %q, which contains %q", token, username, char)
			}
		}

		if strings.HasPrefix(username, ".") || strings.HasPrefix(username, "-") || strings.HasSuffix(username, ".") || strings.HasSuffix(username, "-") {
			t.Fatalf("ActivityPubUsername(%q) = %q, which starts or ends with a separator", token, username)
		}
	})
}

// TestStream_IsPublished_DeleteDate confirms a Stream is published when its outbox flag is set and it is not deleted.
func TestStream_IsPublished_DeleteDate(t *testing.T) {

	require.False(t, Stream{}.IsPublished())

	published := Stream{IsOutbox: delta.NewBool(true)}
	require.True(t, published.IsPublished())

	// A publish date alone does not publish a Stream
	require.False(t, Stream{PublishDate: 1_700_000_000}.IsPublished())

	published.DeleteDate = 1
	require.False(t, published.IsPublished(), "a deleted Stream is not published")

	published.DeleteDate = -1
	require.True(t, published.IsPublished(), "only a positive delete date counts")
}

// TestStream_Toot confirms every status field, and that a label doubles as the content warning.
func TestStream_Toot(t *testing.T) {

	authorID := objectID("aaaaaaaaaaaaaaaaaaaaaaaa")

	stream := Stream{
		StreamID:     objectID("0123456789abcdef01234567"),
		URL:          "https://local.example/0123456789abcdef01234567",
		Label:        "A Title",
		Content:      Content{HTML: "<p>Hello</p>", Raw: "Hello"},
		InReplyTo:    "https://remote.example/notes/1",
		AttributedTo: PersonLink{UserID: authorID, Name: "Alice", Username: "alice", ProfileURL: "https://local.example/@alice"},
		PublishDate:  1_700_000_000,
		EditDate:     1_700_000_060,
		IsFeatured:   true,
		LikeCount:    3,
		ShareCount:   2,
		ReplyCount:   1,
		DislikeCount: 9,
	}

	status := stream.Toot("https://local.example")

	require.Equal(t, "0123456789abcdef01234567", status.ID)
	require.Equal(t, "https://local.example/0123456789abcdef01234567", status.URI)
	require.Equal(t, "https://local.example/0123456789abcdef01234567", status.URL)
	require.Equal(t, "2023-11-14T22:13:20.000Z", status.CreatedAt)
	require.Equal(t, "2023-11-14T22:14:20.000Z", status.EditedAt)
	require.Equal(t, "<p>Hello</p>", status.Content)
	require.Equal(t, "public", status.Visibility)
	require.Equal(t, "A Title", status.SpoilerText)
	require.True(t, status.Sensitive)
	require.True(t, status.Pinned)
	require.Equal(t, 3, status.FavouritesCount)
	require.Equal(t, 2, status.ReblogsCount)
	require.Equal(t, 1, status.RepliesCount)

	// The reply target is passed through as a URL, not converted to a status ID
	require.Equal(t, "https://remote.example/notes/1", status.InReplyToID)

	require.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaa", status.Account.ID)
	require.Equal(t, "alice", status.Account.Username)
	require.Equal(t, "Alice", status.Account.DisplayName)
	require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, status.Account.Avatar)

	// A Stream with no label is not sensitive, and with no dates falls back to the Unix epoch
	status = Stream{}.Toot("")
	require.False(t, status.Sensitive)
	require.Empty(t, status.SpoilerText)
	require.Empty(t, status.EditedAt)
	require.Equal(t, "1970-01-01T00:00:00.000Z", status.CreatedAt)
	require.Equal(t, "public", status.Visibility)
	require.Equal(t, "u_", status.Account.ID)

	// A negative edit date is treated as "never edited"
	require.Empty(t, Stream{EditDate: -5}.Toot("").EditedAt)
}

// TestStream_Toot_VisibilityIgnoresPermissions pins that a private Stream still reports "public".
func TestStream_Toot_VisibilityIgnoresPermissions(t *testing.T) {

	// Looks wrong: visibility is hard-coded, so a Stream that only its owners may view says "public".
	stream := NewStream()
	stream.DefaultAllow = Permissions{MagicGroupIDOwners}

	require.False(t, stream.IsPublic())
	require.Equal(t, "public", stream.Toot("https://local.example").Visibility)
}

// TestStream_DisplayDate confirms a positive publish date wins and the create date, in seconds, is the fallback.
func TestStream_DisplayDate(t *testing.T) {

	// check defines one pair of dates and the display date expected
	check := func(name string, publishDate int64, createDate int64, want int64) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := Stream{PublishDate: publishDate}
			stream.CreateDate = createDate
			require.Equal(t, want, stream.DisplayDate())
			require.Equal(t, want, stream.tootDate())
		})
	}

	check("a publish date wins", 1_700_000_000, 1_600_000_000_000, 1_700_000_000)
	check("no publish date falls back to the create date in seconds", 0, 1_600_000_000_999, 1_600_000_000)
	check("a negative publish date falls back too", -1, 1_600_000_000_000, 1_600_000_000)
	check("neither date", 0, 0, 0)
	check("a publish date of one second", 1, 1_600_000_000_000, 1)
	check("a sub-second create date truncates to zero", 0, 999, 0)
}

// TestStream_Parents confirms the parent and grandparent accessors, with URLs built from the Stream's own URL.
func TestStream_Parents(t *testing.T) {

	greatGrandparentID := objectID("111111111111111111111111")
	grandparentID := objectID("222222222222222222222222")
	parentID := objectID("333333333333333333333333")

	t.Run("a top-level Stream has neither", func(t *testing.T) {
		stream := Stream{URL: "https://local.example/my-stream"}

		require.False(t, stream.HasParent())
		require.False(t, stream.HasGrandparent())
		require.True(t, stream.GrandparentID().IsZero())
		require.Empty(t, stream.GrandparentURL())

		// ParentURL does not check for a parent, so it points at the zero ID
		require.Equal(t, "https://local.example/000000000000000000000000", stream.ParentURL())
	})

	t.Run("a child has a parent and no grandparent", func(t *testing.T) {
		stream := Stream{URL: "https://local.example/my-stream", ParentID: parentID, ParentIDs: id.Slice{parentID}}

		require.True(t, stream.HasParent())
		require.Equal(t, "https://local.example/333333333333333333333333", stream.ParentURL())
		require.False(t, stream.HasGrandparent())
		require.True(t, stream.GrandparentID().IsZero())
		require.Empty(t, stream.GrandparentURL())
	})

	t.Run("a grandchild reads the second-to-last ancestor", func(t *testing.T) {
		stream := Stream{
			URL:       "https://local.example/deep/path?x=1#frag",
			ParentID:  parentID,
			ParentIDs: id.Slice{greatGrandparentID, grandparentID, parentID},
		}

		require.True(t, stream.HasGrandparent())
		require.Equal(t, grandparentID, stream.GrandparentID())

		// Only the path is replaced: the query and fragment of the Stream's own URL are kept
		require.Equal(t, "https://local.example/222222222222222222222222?x=1#frag", stream.GrandparentURL())
		require.Equal(t, "https://local.example/333333333333333333333333?x=1#frag", stream.ParentURL())
	})

	t.Run("a zero grandparent ID yields no URL", func(t *testing.T) {
		stream := Stream{URL: "https://local.example/s", ParentIDs: id.Slice{primitive.NilObjectID, parentID}}

		require.True(t, stream.HasGrandparent())
		require.True(t, stream.GrandparentID().IsZero())
		require.Empty(t, stream.GrandparentURL())
	})

	t.Run("an unparseable URL yields no URLs", func(t *testing.T) {
		stream := Stream{URL: "https://local.example/%zz", ParentID: parentID, ParentIDs: id.Slice{grandparentID, parentID}}

		require.Empty(t, stream.ParentURL())
		require.Empty(t, stream.GrandparentURL())
	})

	t.Run("an opaque URL comes back unchanged", func(t *testing.T) {

		// Looks wrong: "mailto:" style URLs ignore their path, so the "parent URL" is the Stream's own URL.
		stream := Stream{URL: "mailto:alice@local.example", ParentID: parentID, ParentIDs: id.Slice{grandparentID, parentID}}

		require.Equal(t, "mailto:alice@local.example", stream.ParentURL())
		require.Equal(t, "mailto:alice@local.example", stream.GrandparentURL())
	})

	t.Run("an empty URL yields a bare ID", func(t *testing.T) {
		stream := Stream{ParentID: parentID, ParentIDs: id.Slice{grandparentID, parentID}}

		require.Equal(t, "333333333333333333333333", stream.ParentURL())
		require.Equal(t, "222222222222222222222222", stream.GrandparentURL())
	})
}

// FuzzStream_ParentURL confirms any Stream URL builds parent URLs without panic, each ending in the right ID.
func FuzzStream_ParentURL(f *testing.F) {

	f.Add("https://local.example/my-stream")
	f.Add("")
	f.Add("https://local.example/%zz")
	f.Add("://bad")
	f.Add("mailto:a@b.c")
	f.Add("https://local.example/a?x=1#frag")
	f.Add("\xff\x00")

	f.Fuzz(func(t *testing.T, streamURL string) {

		stream := Stream{
			URL:       streamURL,
			ParentID:  objectID("333333333333333333333333"),
			ParentIDs: id.Slice{objectID("222222222222222222222222"), objectID("333333333333333333333333")},
		}

		parentURL := stream.ParentURL()
		grandparentURL := stream.GrandparentURL()

		// Both succeed or both fail, since both parse the same URL
		if (parentURL == "") != (grandparentURL == "") {
			t.Fatalf("for %q, ParentURL = %q but GrandparentURL = %q", streamURL, parentURL, grandparentURL)
		}

		// An opaque URL ("mailto:x") has no path to replace, so it comes back without either ID
		if parsed, err := url.Parse(streamURL); (err == nil) && (parsed.Opaque != "") {
			return
		}

		if (parentURL != "") && !strings.Contains(parentURL, "333333333333333333333333") {
			t.Fatalf("ParentURL(%q) = %q, which lacks the parent ID", streamURL, parentURL)
		}

		if (grandparentURL != "") && !strings.Contains(grandparentURL, "222222222222222222222222") {
			t.Fatalf("GrandparentURL(%q) = %q, which lacks the grandparent ID", streamURL, grandparentURL)
		}
	})
}

// TestStream_SetAttributedTo confirms attribution is written once and never overwritten.
func TestStream_SetAttributedTo(t *testing.T) {

	alice := PersonLink{UserID: primitive.NewObjectID(), Name: "Alice"}
	bob := PersonLink{UserID: primitive.NewObjectID(), Name: "Bob"}

	stream := NewStream()
	stream.SetAttributedTo(alice)
	require.Equal(t, alice, stream.AttributedTo)

	stream.SetAttributedTo(bob)
	require.Equal(t, alice, stream.AttributedTo, "an existing author is kept")

	// "Empty" reads only UserID, ProfileURL and Name, so a link with just a username is replaced whole
	stream.AttributedTo = PersonLink{Username: "@carol@remote.example", IconURL: "https://remote.example/c.png"}
	stream.SetAttributedTo(bob)
	require.Equal(t, bob, stream.AttributedTo)

	// Setting an empty person onto an empty Stream changes nothing
	empty := NewStream()
	empty.SetAttributedTo(PersonLink{})
	require.Equal(t, PersonLink{}, empty.AttributedTo)
}

// TestStream_ActorLink confirms the Stream describes itself as an actor by its label, URL and icon.
func TestStream_ActorLink(t *testing.T) {

	stream := Stream{
		StreamID:     primitive.NewObjectID(),
		Label:        "My Stream",
		URL:          "https://local.example/my-stream",
		IconURL:      "https://local.example/my-stream/icon.png",
		Icon:         "star",
		AttributedTo: PersonLink{UserID: primitive.NewObjectID(), Name: "Alice"},
	}

	require.Equal(t, PersonLink{
		Name:       "My Stream",
		ProfileURL: "https://local.example/my-stream",
		IconURL:    "https://local.example/my-stream/icon.png",
	}, stream.ActorLink())

	require.Equal(t, PersonLink{}, Stream{}.ActorLink())
	require.True(t, Stream{}.ActorLink().IsEmpty())
}

// TestStream_SyndicationData confirms the map handed to syndication targets, key by key.
func TestStream_SyndicationData(t *testing.T) {

	author := PersonLink{UserID: primitive.NewObjectID(), Name: "Alice"}

	stream := Stream{
		StreamID:     objectID("0123456789abcdef01234567"),
		URL:          "https://local.example/s",
		TemplateID:   "article",
		IconURL:      "https://local.example/s/icon.png",
		Label:        "A Title",
		AttributedTo: author,
		Data:         mapof.Any{"key": "value"},
		IsFeatured:   true,
		IsOutbox:     delta.NewBool(true),
		PublishDate:  1_700_000_000,
		Summary:      "not included",
		Content:      Content{HTML: "not included"},
	}
	stream.CreateDate = 1
	stream.UpdateDate = 2
	stream.DeleteDate = 0

	require.Equal(t, mapof.Any{
		"streamId":     "0123456789abcdef01234567",
		"url":          "https://local.example/s",
		"template":     "article",
		"iconUrl":      "https://local.example/s/icon.png",
		"label":        "A Title",
		"attributedTo": author,
		"data":         mapof.Any{"key": "value"},
		"isFeatured":   true,
		"isPublished":  true,
		"publishDate":  int64(1_700_000_000),
		"createDate":   int64(1),
		"updateDate":   int64(2),
		"deleteDate":   int64(0),
	}, stream.SyndicationData())

	// A deleted Stream reports its delete date and is no longer published
	stream.DeleteDate = 3
	result := stream.SyndicationData()
	require.Equal(t, int64(3), result["deleteDate"])
	require.Equal(t, false, result["isPublished"])

	// The zero value yields all thirteen keys
	require.Len(t, Stream{}.SyndicationData(), 13)
}

// TestStream_UpdateAttachmentURLs_Edges confirms a matching Data value and a matching icon are both rewritten.
func TestStream_UpdateAttachmentURLs_Edges(t *testing.T) {

	const remote = "https://remote.example/image.png"
	const local = "https://local.example/attachments/1"

	t.Run("matching values are replaced and the rest are kept", func(t *testing.T) {
		stream := Stream{
			IconURL: remote,
			Data: mapof.Any{
				"image":     remote,
				"thumbnail": remote,
				"other":     "https://remote.example/other.png",
				"prefix":    remote + "?size=large",
				"count":     7,
				"nested":    mapof.Any{"image": remote},
			},
		}

		stream.UpdateAttachmentURLs(remote, local)

		require.Equal(t, local, stream.IconURL)
		require.Equal(t, mapof.Any{
			"image":     local,
			"thumbnail": local,
			"other":     "https://remote.example/other.png",
			"prefix":    remote + "?size=large",
			"count":     7,
			"nested":    mapof.Any{"image": remote},
		}, stream.Data, "only whole, top-level values are rewritten")
	})

	t.Run("no match changes nothing", func(t *testing.T) {
		stream := Stream{IconURL: "https://local.example/icon.png", Data: mapof.Any{"image": "https://local.example/a.png"}}

		stream.UpdateAttachmentURLs(remote, local)

		require.Equal(t, "https://local.example/icon.png", stream.IconURL)
		require.Equal(t, mapof.Any{"image": "https://local.example/a.png"}, stream.Data)
	})

	t.Run("a nil Data map is safe", func(t *testing.T) {
		stream := Stream{IconURL: remote}

		require.NotPanics(t, func() { stream.UpdateAttachmentURLs(remote, local) })
		require.Equal(t, local, stream.IconURL)
		require.Nil(t, stream.Data)
	})

	t.Run("a non-string value is compared by its string form", func(t *testing.T) {
		stream := Stream{Data: mapof.Any{"count": 7}}

		stream.UpdateAttachmentURLs("7", local)

		require.Equal(t, mapof.Any{"count": local}, stream.Data)
	})

	t.Run("an empty remote URL overwrites every empty value", func(t *testing.T) {

		// Looks wrong: nothing refuses an empty remote URL, so every blank field takes the local URL.
		stream := Stream{Data: mapof.Any{"blank": "", "set": "kept"}}

		stream.UpdateAttachmentURLs("", local)

		require.Equal(t, local, stream.IconURL)
		require.Equal(t, local, stream.Data["blank"])
		require.Equal(t, "kept", stream.Data["set"])
	})
}

// TestStream_Update confirms which fields are copied from the other Stream, and pins the ones that are not.
func TestStream_Update(t *testing.T) {

	other := NewStream()
	other.ParentID = primitive.NewObjectID()
	other.ParentIDs = id.Slice{other.ParentID}
	other.Rank = 1
	other.RankAlt = 2
	other.StartDate = datetime.DateTime{Time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	other.EndDate = datetime.DateTime{Time: time.Date(2026, 1, 3, 3, 4, 5, 0, time.UTC)}
	other.NavigationID = "nav"
	other.TemplateID = "article"
	other.ParentTemplateID = "folder"
	other.StateID = delta.NewString("published")
	other.SocialRole = "Article"
	other.Groups["viewer"] = id.Slice{primitive.NewObjectID()}
	other.Circles["viewer"] = id.Slice{primitive.NewObjectID()}
	other.Products["viewer"] = id.Slice{primitive.NewObjectID()}
	other.PrivilegeIDs = Permissions{primitive.NewObjectID()}
	other.DefaultAllow = Permissions{MagicGroupIDAnonymous}
	other.URL = "https://local.example/s"
	other.Token = delta.NewString("s")
	other.Label = "Label"
	other.Summary = "Summary"
	other.IconURL = "https://local.example/s/icon.png"
	other.Icon = "star"
	other.Context = "https://local.example/context"
	other.InReplyTo = "https://remote.example/notes/1"
	other.AttributedTo = PersonLink{UserID: primitive.NewObjectID(), Name: "Alice"}
	other.Content = Content{Format: "HTML", Raw: "raw", HTML: "<p>html</p>"}
	other.Widgets = append(other.Widgets, NewStreamWidget("links", "Links", "TOP"))
	other.Hashtags = sliceof.String{"tag"}
	other.Tags = TagList{{Type: vocab.LinkTypeHashtag, Name: "tag"}}
	other.Data = mapof.Any{"key": "value"}
	other.Syndication = delta.NewSlice("bluesky")
	other.PublishDate = 1_700_000_000
	other.IsFeatured = true
	other.IsOutbox = delta.NewBool(true)
	other.Fingerprint = delta.NewString("abc123")
	other.ReplyPolicy = ReplyPolicyNobody
	other.CreateDate = 1
	other.UpdateDate = 2
	other.Revision = 3

	// These fields are set on the source but Update does not copy them
	other.Location.Name = "Somewhere"
	other.MovedTo = "https://elsewhere.example/s"
	other.EditDate = 1_700_000_060
	other.IsSubscribable = true
	other.ReplyCount = 4
	other.LikeCount = 5
	other.DislikeCount = 6
	other.ShareCount = 7

	var stream Stream
	stream.Update(other)

	// Looks wrong: Location, MovedTo, EditDate, IsSubscribable and the four counts are left behind.
	expected := other
	expected.Location = stream.Location
	expected.MovedTo = ""
	expected.EditDate = 0
	expected.IsSubscribable = false
	expected.ReplyCount = 0
	expected.LikeCount = 0
	expected.DislikeCount = 0
	expected.ShareCount = 0

	require.Equal(t, expected, stream)
	require.Empty(t, stream.Location.Name)

	// The fields Update skips keep whatever the receiver already had
	receiver := Stream{MovedTo: "https://kept.example", EditDate: 99, LikeCount: 12, IsSubscribable: true}
	receiver.Update(Stream{})

	require.Equal(t, "https://kept.example", receiver.MovedTo)
	require.Equal(t, int64(99), receiver.EditDate)
	require.Equal(t, 12, receiver.LikeCount)
	require.True(t, receiver.IsSubscribable)
	require.True(t, receiver.StreamID.IsZero())
}

// TestStream_Update_CopiesEditDate confirms that Update carries the edit date and the content fingerprint,
// so a promoted draft keeps them and its next save compares against what was promoted
func TestStream_Update_CopiesEditDate(t *testing.T) {

	source := NewStream()
	source.EditDate = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC).Unix()
	source.ContentFingerprint = "promoted"

	target := NewStream()
	target.Update(source)
	require.Equal(t, source.EditDate, target.EditDate)
	require.Equal(t, source.ContentFingerprint, target.ContentFingerprint)

	// An Update from a Stream that was never edited clears it
	target.Update(NewStream())
	require.Zero(t, target.EditDate)
	require.Empty(t, target.ContentFingerprint)
}
