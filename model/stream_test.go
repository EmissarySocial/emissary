package model

import (
	"encoding/json"
	"maps"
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
