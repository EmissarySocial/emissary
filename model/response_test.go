package model

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestResponse verifies that every Response property round-trips through the schema
func TestResponse(t *testing.T) {

	s := schema.New(ResponseSchema())
	response := NewResponse()

	tests := []tableTestItem{
		{"responseId", "000000000000000000000001", nil},
		{"userId", "000000000000000000000001", nil},
		{"type", vocab.ActivityTypeAnnounce, nil},
		{"actor", "http://actor.com", nil},
		{"object", "https://example/object", nil},
		{"content", "😀", nil},
	}

	tableTest_Schema(t, &s, &response, tests)
}

/******************************************
 * ConflictingResponseTypes
 ******************************************/

// A Like displaces a previous Like (a repeat) and a previous Dislike (a contradiction).
func TestConflictingResponseTypes_Like(t *testing.T) {
	require.ElementsMatch(t,
		[]string{vocab.ActivityTypeLike, vocab.ActivityTypeDislike},
		ConflictingResponseTypes(vocab.ActivityTypeLike),
	)
}

// A Dislike displaces exactly the same set, so the rule is symmetric.
func TestConflictingResponseTypes_Dislike(t *testing.T) {
	require.ElementsMatch(t,
		[]string{vocab.ActivityTypeLike, vocab.ActivityTypeDislike},
		ConflictingResponseTypes(vocab.ActivityTypeDislike),
	)
}

// An Announce is independent: sharing a post you also liked is not a contradiction.
func TestConflictingResponseTypes_Announce(t *testing.T) {
	require.Equal(t,
		[]string{vocab.ActivityTypeAnnounce},
		ConflictingResponseTypes(vocab.ActivityTypeAnnounce),
	)
}

// An unrecognized type conflicts with itself alone, so it still cannot duplicate.
func TestConflictingResponseTypes_Unknown(t *testing.T) {
	require.Equal(t, []string{"Bookmark"}, ConflictingResponseTypes("Bookmark"))
	require.Equal(t, []string{""}, ConflictingResponseTypes(""))
}

// Like and Dislike must return identical slices, in identical ORDER.  queries/sync joins this
// result into a map key to bucket the reactions that displace each other, so a difference in
// order would split the pair into two buckets and let a contradiction survive the cleanup.
func TestConflictingResponseTypes_LikeAndDislikeAreIdentical(t *testing.T) {
	require.Equal(t,
		ConflictingResponseTypes(vocab.ActivityTypeLike),
		ConflictingResponseTypes(vocab.ActivityTypeDislike),
	)
}

// The result always includes the type itself, so re-reacting replaces instead of duplicating.
func TestConflictingResponseTypes_AlwaysIncludesItself(t *testing.T) {

	for _, responseType := range []string{
		vocab.ActivityTypeLike,
		vocab.ActivityTypeDislike,
		vocab.ActivityTypeAnnounce,
		"Bookmark",
		"",
	} {
		require.Contains(t, ConflictingResponseTypes(responseType), responseType)
	}
}

// TestNewResponse confirms a new Response has a fresh ID and is otherwise empty.
func TestNewResponse(t *testing.T) {

	first := NewResponse()
	second := NewResponse()

	require.False(t, first.ResponseID.IsZero())
	require.NotEqual(t, first.ResponseID, second.ResponseID)
	require.True(t, first.IsEmpty())
	require.False(t, first.NotEmpty())
	require.True(t, first.UserID.IsZero())
}

// TestResponse_ID confirms ID returns the hex form of the ResponseID.
func TestResponse_ID(t *testing.T) {
	require.Equal(t, "0123456789abcdef01234567", Response{ResponseID: objectID("0123456789abcdef01234567")}.ID())
	require.Equal(t, "000000000000000000000000", Response{}.ID())
}

// TestResponse_Fields pins the projection used when responses are listed.
func TestResponse_Fields(t *testing.T) {
	require.Equal(t, []string{"_id", "userId", "actor", "object", "type", "summary", "content", "createDate"}, Response{}.Fields())
}

// TestResponse_ActivityPubURL confirms the collection in the URL follows the type, with "shared" for everything else.
func TestResponse_ActivityPubURL(t *testing.T) {

	// check defines one response type and the URL suffix it yields
	check := func(name string, responseType string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			response := Response{
				ResponseID: objectID("0123456789abcdef01234567"),
				Actor:      "https://local.example/@alice",
				Type:       responseType,
			}
			require.Equal(t, want, response.ActivityPubURL())
		})
	}

	check("a Like", vocab.ActivityTypeLike, "https://local.example/@alice/pub/liked/0123456789abcdef01234567")
	check("a Dislike", vocab.ActivityTypeDislike, "https://local.example/@alice/pub/disliked/0123456789abcdef01234567")
	check("an Announce", vocab.ActivityTypeAnnounce, "https://local.example/@alice/pub/shared/0123456789abcdef01234567")
	check("an empty type falls back to shared", "", "https://local.example/@alice/pub/shared/0123456789abcdef01234567")
	check("an unknown type falls back to shared", "EmojiReact", "https://local.example/@alice/pub/shared/0123456789abcdef01234567")
	check("a lower case type falls back to shared", "like", "https://local.example/@alice/pub/shared/0123456789abcdef01234567")

	// With no actor, the URL is root-relative
	require.Equal(t, "/pub/shared/000000000000000000000000", Response{}.ActivityPubURL())
}

// TestResponse_GetJSONLD confirms the activity document, and that optional properties appear only when set.
func TestResponse_GetJSONLD(t *testing.T) {

	t.Run("a complete Like", func(t *testing.T) {
		response := Response{
			ResponseID: objectID("0123456789abcdef01234567"),
			UserID:     primitive.NewObjectID(),
			Actor:      "https://local.example/@alice",
			Object:     "https://remote.example/notes/1",
			Type:       vocab.ActivityTypeLike,
			Summary:    "Because it was good",
			Content:    "👍",
		}
		response.CreateDate = 1_700_000_000_000

		require.Equal(t, mapof.Any{
			vocab.AtContext:         vocab.ContextTypeActivityStreams,
			vocab.PropertyID:        "https://local.example/@alice/pub/liked/0123456789abcdef01234567",
			vocab.PropertyType:      vocab.ActivityTypeLike,
			vocab.PropertyActor:     "https://local.example/@alice",
			vocab.PropertyObject:    "https://remote.example/notes/1",
			vocab.PropertyPublished: "2023-11-14T22:13:20Z",
			vocab.PropertySummary:   "Because it was good",
			vocab.PropertyContent:   "👍",
		}, response.GetJSONLD())
	})

	t.Run("summary and content are omitted when empty", func(t *testing.T) {
		response := Response{Actor: "https://local.example/@alice", Object: "https://remote.example/notes/1", Type: vocab.ActivityTypeAnnounce}
		response.CreateDate = 1_700_000_000_000

		result := response.GetJSONLD()
		require.NotContains(t, result, vocab.PropertySummary)
		require.NotContains(t, result, vocab.PropertyContent)
		require.Equal(t, vocab.ActivityTypeAnnounce, result[vocab.PropertyType])
		require.Equal(t, "https://remote.example/notes/1", result[vocab.PropertyObject])
	})

	t.Run("the zero value still reports its five required properties", func(t *testing.T) {
		result := Response{}.GetJSONLD()

		require.Equal(t, vocab.ContextTypeActivityStreams, result[vocab.AtContext])
		require.Equal(t, "/pub/shared/000000000000000000000000", result[vocab.PropertyID])
		require.Equal(t, "", result[vocab.PropertyType])
		require.Equal(t, "", result[vocab.PropertyActor])
		require.Equal(t, "", result[vocab.PropertyObject])

		// A Response that was never saved has no create date, so "published" is left out
		require.Empty(t, Response{}.ActivityPubCreateDate())
		require.NotContains(t, result, vocab.PropertyPublished)
		require.Len(t, result, 5)
	})
}

// TestResponse_IsEqual confirms equality reads only Actor, Object, Type and Content.
func TestResponse_IsEqual(t *testing.T) {

	base := Response{
		ResponseID: primitive.NewObjectID(),
		UserID:     primitive.NewObjectID(),
		Actor:      "https://local.example/@alice",
		Object:     "https://remote.example/notes/1",
		Type:       vocab.ActivityTypeLike,
		Summary:    "summary",
		Content:    "👍",
	}

	require.True(t, base.IsEqual(base))
	require.True(t, Response{}.IsEqual(Response{}))

	// The IDs, the summary, and the journal do not take part
	other := base
	other.ResponseID = primitive.NewObjectID()
	other.UserID = primitive.NewObjectID()
	other.Summary = "another summary"
	other.CreateDate = 12345
	require.True(t, base.IsEqual(other))
	require.True(t, other.IsEqual(base))

	// Each of the four compared fields breaks equality on its own
	changes := map[string]func(*Response){
		"actor":   func(response *Response) { response.Actor = "https://local.example/@bob" },
		"object":  func(response *Response) { response.Object = "https://remote.example/notes/2" },
		"type":    func(response *Response) { response.Type = vocab.ActivityTypeDislike },
		"content": func(response *Response) { response.Content = "👎" },
	}

	for name, change := range changes {
		other := base
		change(&other)
		require.False(t, base.IsEqual(other), "a different %s", name)
	}
}

// TestResponse_Dates confirms the create date is reported in RFC 3339 and in whole seconds.
func TestResponse_Dates(t *testing.T) {

	response := Response{}
	response.CreateDate = 1_700_000_000_999

	require.Equal(t, "2023-11-14T22:13:20Z", response.ActivityPubCreateDate())
	require.Equal(t, int64(1_700_000_000), response.CreateDateSeconds())

	require.Zero(t, Response{}.CreateDateSeconds())

	response.CreateDate = -1999
	require.Equal(t, int64(-1), response.CreateDateSeconds(), "division truncates toward zero")
}

// TestResponse_IsEmpty confirms a Response is empty exactly when it has no Type.
func TestResponse_IsEmpty(t *testing.T) {

	require.True(t, Response{}.IsEmpty())
	require.False(t, Response{}.NotEmpty())

	// Every other field can be set and the Response still counts as empty
	untyped := Response{ResponseID: primitive.NewObjectID(), Actor: "a", Object: "b", Content: "c"}
	require.True(t, untyped.IsEmpty())

	typed := Response{Type: vocab.ActivityTypeLike}
	require.False(t, typed.IsEmpty())
	require.True(t, typed.NotEmpty())

	require.False(t, Response{Type: " "}.IsEmpty(), "whitespace is not empty")
}

// TestResponse_AccessLister confirms a Response has one state, no author, and belongs only to its owner.
func TestResponse_AccessLister(t *testing.T) {

	ownerID := objectID("0123456789abcdef01234567")
	response := Response{UserID: ownerID}

	require.Equal(t, "default", response.State())

	require.False(t, response.IsAuthor(ownerID))
	require.False(t, response.IsAuthor(primitive.NilObjectID))

	require.True(t, response.IsMyself(ownerID))
	require.False(t, response.IsMyself(primitive.NewObjectID()))
	require.False(t, response.IsMyself(primitive.NilObjectID))
	require.False(t, (&Response{}).IsMyself(primitive.NilObjectID), "a zero ID never matches, even a zero owner")

	require.Equal(t, Permissions{}, response.RolesToGroupIDs())
	require.Equal(t, Permissions{MagicGroupIDAnonymous, MagicGroupIDAuthenticated}, response.RolesToGroupIDs(MagicRoleAnonymous, MagicRoleAuthenticated))
	require.Equal(t, Permissions{ownerID, ownerID}, response.RolesToGroupIDs(MagicRoleMyself, MagicRoleAuthor))
	require.Equal(t, Permissions{}, response.RolesToGroupIDs(MagicRoleOwner, "editor"))
	require.Equal(t, Permissions{}, (&Response{}).RolesToGroupIDs(MagicRoleMyself))

	require.Empty(t, response.RolesToPrivilegeIDs())
	require.Empty(t, response.RolesToPrivilegeIDs(MagicRoleMyself, "editor"))
}

// TestResponse_Toot confirms that the status and its account have encoded IDs, with default images.
func TestResponse_Toot(t *testing.T) {

	response := Response{
		ResponseID: objectID("0123456789abcdef01234567"),
		Actor:      "https://local.example/@alice",
		Object:     "https://remote.example/notes/1",
		Type:       vocab.ActivityTypeLike,
	}

	status := response.Toot("https://local.example")

	// Both IDs are encoded, because the Mastodon API routes an ID as a single path segment
	require.Equal(t, EncodeRemoteStatusID("https://local.example/@alice/pub/liked/0123456789abcdef01234567"), status.ID)
	require.Equal(t, "https://local.example/@alice/pub/liked/0123456789abcdef01234567", status.URI)
	require.Equal(t, EncodeRemoteAccountID("https://local.example/@alice"), status.Account.ID)
	require.Equal(t, "https://local.example/@alice", status.Account.URL)

	require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, status.Account.Avatar)
	require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, status.Account.AvatarStatic)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, status.Account.Header)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, status.Account.HeaderStatic)

	// Nothing else is filled in
	require.Empty(t, status.URL)
	require.Empty(t, status.Content)
	require.Empty(t, status.CreatedAt)
	require.Empty(t, status.Account.Username)
}
