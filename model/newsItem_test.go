package model

import (
	"math"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewsItemSchema returns the rosetta schema that describes a TestNewsItem
func TestNewsItemSchema(t *testing.T) {

	activity := NewNewsItem()
	s := schema.New(NewsItemSchema())

	table := []tableTestItem{
		{"newsItemId", "123456781234567812345678", nil},
		{"userId", "876543218765432187654321", nil},
		{"followingId", "abcdef218765432187654321", nil},
		{"folderId", "fedcba218765432187654321", nil},
		{"socialRole", "Article", nil},
		{"origin.url", "https://origin.url", nil},
		{"references.0.url", "https://first.reference.url", nil},
		{"references.1.url", "https://another.reference.url", nil},
		{"url", "https://message.url", nil},
		{"inReplyTo", "https://url.com", nil},
		{"stateId", "UNREAD", nil},
		{"publishDate", "123", int64(123)},
		{"readDate", 456, int64(456)},
		{"rank", "123", int64(123)},
	}

	tableTest_Schema(t, &s, &activity, table)
}

// TestNewNewsItem confirms a new NewsItem is unread, with a fresh ID and empty, non-nil collections.
func TestNewNewsItem(t *testing.T) {

	first := NewNewsItem()
	second := NewNewsItem()

	require.False(t, first.NewsItemID.IsZero())
	require.NotEqual(t, first.NewsItemID, second.NewsItemID)
	require.Equal(t, NewsItemStateUnread, first.StateID)
	require.Equal(t, int64(math.MaxInt64), first.ReadDate)
	require.True(t, first.NotRead())
	require.False(t, first.IsRead())
	require.True(t, first.Origin.IsEmpty())
	require.NotNil(t, first.References)
	require.Empty(t, first.References)
	require.NotNil(t, first.Response)
	require.Empty(t, first.Response)
}

// TestNewsItem_Fields pins the projection used when news items are listed.
func TestNewsItem_Fields(t *testing.T) {

	expected := []string{"_id", "userId", "socialRole", "origin", "url", "folderId", "publishDate", "rank", "response", "stateId", "readDate", "createDate", "updateDate"}

	require.Equal(t, expected, NewsItemFields())
	require.Equal(t, expected, NewsItem{}.Fields())
}

// TestNewsItem_ID confirms ID and MessageID both report the NewsItemID.
func TestNewsItem_ID(t *testing.T) {

	newsItemID := objectID("0123456789abcdef01234567")
	newsItem := NewsItem{NewsItemID: newsItemID}

	require.Equal(t, "0123456789abcdef01234567", newsItem.ID())
	require.Equal(t, newsItemID, newsItem.MessageID())
	require.Equal(t, "000000000000000000000000", NewsItem{}.ID())
	require.True(t, NewsItem{}.MessageID().IsZero())
}

// TestNewsItem_AccessLister confirms a NewsItem has one state, no author, and belongs only to its owner.
func TestNewsItem_AccessLister(t *testing.T) {

	ownerID := objectID("0123456789abcdef01234567")
	newsItem := NewsItem{UserID: ownerID}

	require.Equal(t, "default", newsItem.State())

	require.False(t, newsItem.IsAuthor(ownerID))
	require.False(t, newsItem.IsAuthor(primitive.NilObjectID))

	require.True(t, newsItem.IsMyself(ownerID))
	require.False(t, newsItem.IsMyself(primitive.NewObjectID()))
	require.False(t, newsItem.IsMyself(primitive.NilObjectID))
	require.False(t, (&NewsItem{}).IsMyself(primitive.NilObjectID), "a zero ID never matches, even a zero owner")

	require.Equal(t, Permissions{}, newsItem.RolesToGroupIDs())
	require.Equal(t, Permissions{MagicGroupIDAnonymous, MagicGroupIDAuthenticated}, newsItem.RolesToGroupIDs(MagicRoleAnonymous, MagicRoleAuthenticated))
	require.Equal(t, Permissions{ownerID, ownerID}, newsItem.RolesToGroupIDs(MagicRoleMyself, MagicRoleAuthor))
	require.Equal(t, Permissions{}, newsItem.RolesToGroupIDs(MagicRoleOwner, "editor"))
	require.Equal(t, Permissions{}, (&NewsItem{}).RolesToGroupIDs(MagicRoleMyself))

	require.Empty(t, newsItem.RolesToPrivilegeIDs())
	require.Empty(t, newsItem.RolesToPrivilegeIDs(MagicRoleMyself, "editor"))
}

// TestNewsItem_RankSeconds confirms the millisecond rank is divided down, truncating toward zero.
func TestNewsItem_RankSeconds(t *testing.T) {

	require.Equal(t, int64(0), NewsItem{}.RankSeconds())
	require.Equal(t, int64(0), NewsItem{Rank: 999}.RankSeconds())
	require.Equal(t, int64(1), NewsItem{Rank: 1000}.RankSeconds())
	require.Equal(t, int64(1_700_000_000), NewsItem{Rank: 1_700_000_000_123}.RankSeconds())
	require.Equal(t, int64(0), NewsItem{Rank: -999}.RankSeconds())
	require.Equal(t, int64(-1), NewsItem{Rank: -1999}.RankSeconds())
	require.Equal(t, int64(math.MaxInt64/1000), NewsItem{Rank: math.MaxInt64}.RankSeconds())

	require.Equal(t, int64(1_700_000_000_123), NewsItem{Rank: 1_700_000_000_123}.GetRank())
	require.Zero(t, NewsItem{}.GetRank())
}

// TestNewsItem_IsRead confirms read status follows ReadDate alone, with MaxInt64 as "unread".
func TestNewsItem_IsRead(t *testing.T) {

	// check defines one ReadDate and the read status it yields
	check := func(name string, readDate int64, wantRead bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			newsItem := NewsItem{ReadDate: readDate}
			require.Equal(t, wantRead, newsItem.IsRead())
			require.Equal(t, !wantRead, newsItem.NotRead())
		})
	}

	check("MaxInt64 is unread", math.MaxInt64, false)
	check("one second short of MaxInt64 is read", math.MaxInt64-1, true)
	check("a real timestamp is read", 1_700_000_000, true)
	check("a negative timestamp is read", -1, true)

	// A struct built without the constructor has ReadDate 0, which reads as "read"
	check("the zero value is read", 0, true)
}

// TestNewsItem_Responses confirms each response flag is set by a non-zero ID under its own activity type.
func TestNewsItem_Responses(t *testing.T) {

	responseID := primitive.NewObjectID()

	// A nil Response map is safe to read
	empty := NewsItem{}
	require.False(t, empty.IsLiked())
	require.False(t, empty.IsDisliked())
	require.False(t, empty.IsAnnounced())

	liked := NewsItem{Response: id.Map{vocab.ActivityTypeLike: responseID}}
	require.True(t, liked.IsLiked())
	require.False(t, liked.IsDisliked())
	require.False(t, liked.IsAnnounced())

	disliked := NewsItem{Response: id.Map{vocab.ActivityTypeDislike: responseID}}
	require.False(t, disliked.IsLiked())
	require.True(t, disliked.IsDisliked())
	require.False(t, disliked.IsAnnounced())

	announced := NewsItem{Response: id.Map{vocab.ActivityTypeAnnounce: responseID}}
	require.False(t, announced.IsLiked())
	require.False(t, announced.IsDisliked())
	require.True(t, announced.IsAnnounced())

	// A key that is present with a zero ID does not count, and keys are case-sensitive
	zeroed := NewsItem{Response: id.Map{vocab.ActivityTypeLike: primitive.NilObjectID, "like": responseID, "LIKE": responseID}}
	require.False(t, zeroed.IsLiked())
}

// TestNewsItem_MarkMethods walks every Mark method from every starting state.
func TestNewsItem_MarkMethods(t *testing.T) {

	const readAt = int64(1_600_000_000)

	// check defines one transition: the method, the starting state, and what must result
	check := func(name string, mark func(*NewsItem) bool, startState string, startReadDate int64, wantChanged bool, wantState string, wantUnread bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			newsItem := NewsItem{StateID: startState, ReadDate: startReadDate}

			before := time.Now().Unix()
			require.Equal(t, wantChanged, mark(&newsItem))
			after := time.Now().Unix()

			require.Equal(t, wantState, newsItem.StateID)

			switch {

			// An unread result always has the MaxInt64 sentinel
			case wantUnread:
				require.Equal(t, int64(math.MaxInt64), newsItem.ReadDate)

			// A date that was already set is never overwritten
			case startReadDate != math.MaxInt64:
				require.Equal(t, startReadDate, newsItem.ReadDate)

			// Otherwise the date was stamped during the call
			default:
				require.GreaterOrEqual(t, newsItem.ReadDate, before)
				require.LessOrEqual(t, newsItem.ReadDate, after)
			}
		})
	}

	const unread = int64(math.MaxInt64)

	check("MarkRead reads an unread item and stamps the date", (*NewsItem).MarkRead, NewsItemStateUnread, unread, true, NewsItemStateRead, false)
	check("MarkRead reads an item with new replies", (*NewsItem).MarkRead, NewsItemStateNewReplies, unread, true, NewsItemStateRead, false)
	check("MarkRead keeps an existing read date", (*NewsItem).MarkRead, NewsItemStateNewReplies, readAt, true, NewsItemStateRead, false)
	check("MarkRead does nothing to a read item", (*NewsItem).MarkRead, NewsItemStateRead, readAt, false, NewsItemStateRead, false)
	check("MarkRead does nothing to a muted item", (*NewsItem).MarkRead, NewsItemStateMuted, unread, false, NewsItemStateMuted, true)
	check("MarkRead reads an item with an empty state", (*NewsItem).MarkRead, "", unread, true, NewsItemStateRead, false)
	check("MarkRead reads an item with an unknown state", (*NewsItem).MarkRead, "BOGUS", readAt, true, NewsItemStateRead, false)

	check("MarkUnmuted turns a muted item into a read one", (*NewsItem).MarkUnmuted, NewsItemStateMuted, unread, true, NewsItemStateRead, false)
	check("MarkUnmuted keeps an existing read date", (*NewsItem).MarkUnmuted, NewsItemStateMuted, readAt, true, NewsItemStateRead, false)
	check("MarkUnmuted does nothing to an unread item", (*NewsItem).MarkUnmuted, NewsItemStateUnread, unread, false, NewsItemStateUnread, true)
	check("MarkUnmuted does nothing to a read item", (*NewsItem).MarkUnmuted, NewsItemStateRead, readAt, false, NewsItemStateRead, false)
	check("MarkUnmuted does nothing to an item with new replies", (*NewsItem).MarkUnmuted, NewsItemStateNewReplies, unread, false, NewsItemStateNewReplies, true)

	check("MarkUnread clears the read date of a read item", (*NewsItem).MarkUnread, NewsItemStateRead, readAt, true, NewsItemStateUnread, true)
	check("MarkUnread un-mutes a muted item", (*NewsItem).MarkUnread, NewsItemStateMuted, readAt, true, NewsItemStateUnread, true)
	check("MarkUnread resets an item with new replies", (*NewsItem).MarkUnread, NewsItemStateNewReplies, unread, true, NewsItemStateUnread, true)
	check("MarkUnread does nothing to an unread item", (*NewsItem).MarkUnread, NewsItemStateUnread, unread, false, NewsItemStateUnread, true)

	check("MarkMuted mutes an unread item and stamps the read date", (*NewsItem).MarkMuted, NewsItemStateUnread, unread, true, NewsItemStateMuted, false)
	check("MarkMuted mutes a read item and keeps its read date", (*NewsItem).MarkMuted, NewsItemStateRead, readAt, true, NewsItemStateMuted, false)
	check("MarkMuted mutes an item with new replies and stamps the read date", (*NewsItem).MarkMuted, NewsItemStateNewReplies, unread, true, NewsItemStateMuted, false)
	check("MarkMuted does nothing to a muted item", (*NewsItem).MarkMuted, NewsItemStateMuted, readAt, false, NewsItemStateMuted, false)

	check("MarkNewReplies flags a read item and clears its read date", (*NewsItem).MarkNewReplies, NewsItemStateRead, readAt, true, NewsItemStateNewReplies, true)
	check("MarkNewReplies does nothing to an unread item", (*NewsItem).MarkNewReplies, NewsItemStateUnread, unread, false, NewsItemStateUnread, true)
	check("MarkNewReplies does nothing to a muted item", (*NewsItem).MarkNewReplies, NewsItemStateMuted, readAt, false, NewsItemStateMuted, false)
	check("MarkNewReplies does nothing when already flagged", (*NewsItem).MarkNewReplies, NewsItemStateNewReplies, unread, false, NewsItemStateNewReplies, true)
	check("MarkNewReplies flags an item with an empty state", (*NewsItem).MarkNewReplies, "", readAt, true, NewsItemStateNewReplies, true)
}

// TestNewsItem_MarkUnread_KeepsStaleDateWhenAlreadyUnread pins that an UNREAD item's read date is not repaired.
func TestNewsItem_MarkUnread_KeepsStaleDateWhenAlreadyUnread(t *testing.T) {

	// Looks wrong: the state says UNREAD but the date says read, and MarkUnread leaves the mismatch alone.
	newsItem := NewsItem{StateID: NewsItemStateUnread, ReadDate: 1_600_000_000}

	require.False(t, newsItem.MarkUnread())
	require.Equal(t, int64(1_600_000_000), newsItem.ReadDate)
	require.True(t, newsItem.IsRead())
}

// TestNewsItem_SetState confirms each state name runs its Mark method and unknown names change nothing.
func TestNewsItem_SetState(t *testing.T) {

	// check defines one SetState call and the state expected afterward
	check := func(name string, startState string, stateID string, wantState string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			newsItem := NewsItem{StateID: startState, ReadDate: math.MaxInt64}
			newsItem.SetState(stateID)
			require.Equal(t, wantState, newsItem.StateID)
		})
	}

	check("READ reads an unread item", NewsItemStateUnread, NewsItemStateRead, NewsItemStateRead)
	check("UNREAD resets a read item", NewsItemStateRead, NewsItemStateUnread, NewsItemStateUnread)
	check("MUTED mutes an unread item", NewsItemStateUnread, NewsItemStateMuted, NewsItemStateMuted)
	check("NEW-REPLIES flags a read item", NewsItemStateRead, NewsItemStateNewReplies, NewsItemStateNewReplies)

	// UNMUTED is a command, not a stored state: a muted item lands on READ
	check("UNMUTED turns a muted item into a read one", NewsItemStateMuted, NewsItemStateUnmuted, NewsItemStateRead)
	check("UNMUTED does nothing to an unread item", NewsItemStateUnread, NewsItemStateUnmuted, NewsItemStateUnread)

	check("READ does not override MUTED", NewsItemStateMuted, NewsItemStateRead, NewsItemStateMuted)
	check("an unknown state is ignored", NewsItemStateUnread, "BOGUS", NewsItemStateUnread)
	check("an empty state is ignored", NewsItemStateRead, "", NewsItemStateRead)
	check("a lower case state is ignored", NewsItemStateUnread, "read", NewsItemStateUnread)
}

// TestNewsItem_AddReference confirms references are de-duplicated by URL and the first one fills an empty Origin.
func TestNewsItem_AddReference(t *testing.T) {

	t.Run("the first reference becomes the origin and is also listed", func(t *testing.T) {
		newsItem := NewNewsItem()
		reference := OriginLink{Type: OriginTypeAnnounce, URL: "https://example.com/@a", Label: "A"}

		require.True(t, newsItem.AddReference(reference))
		require.Equal(t, reference, newsItem.Origin)
		require.Equal(t, sliceof.Object[OriginLink]{reference}, newsItem.References)
		require.Equal(t, NewsItemStateUnread, newsItem.StateID)
	})

	t.Run("a reference equal to the origin is refused", func(t *testing.T) {
		newsItem := NewNewsItem()
		newsItem.Origin = OriginLink{Type: OriginTypePrimary, URL: "https://example.com/@a"}

		// Equality is by URL alone, so a different type and label still count as the same origin
		require.False(t, newsItem.AddReference(OriginLink{Type: OriginTypeLike, URL: "https://example.com/@a", Label: "other"}))
		require.Empty(t, newsItem.References)
	})

	t.Run("a second reference is appended and the origin is kept", func(t *testing.T) {
		newsItem := NewNewsItem()
		origin := OriginLink{Type: OriginTypePrimary, URL: "https://example.com/@a"}
		second := OriginLink{Type: OriginTypeLike, URL: "https://example.com/@b"}
		newsItem.Origin = origin

		require.True(t, newsItem.AddReference(second))
		require.Equal(t, origin, newsItem.Origin)
		require.Equal(t, sliceof.Object[OriginLink]{second}, newsItem.References)

		// The same URL a second time is refused
		require.False(t, newsItem.AddReference(OriginLink{Type: OriginTypeAnnounce, URL: "https://example.com/@b"}))
		require.Len(t, newsItem.References, 1)
	})

	t.Run("a reply reference flags a read item with new replies", func(t *testing.T) {
		newsItem := NewNewsItem()
		newsItem.Origin = OriginLink{URL: "https://example.com/@a"}
		newsItem.StateID = NewsItemStateRead
		newsItem.ReadDate = 1_600_000_000

		require.True(t, newsItem.AddReference(OriginLink{Type: OriginTypeReply, URL: "https://example.com/@b"}))
		require.Equal(t, NewsItemStateNewReplies, newsItem.StateID)
		require.Equal(t, int64(math.MaxInt64), newsItem.ReadDate)
	})

	t.Run("a reply reference leaves a muted item muted", func(t *testing.T) {
		newsItem := NewNewsItem()
		newsItem.Origin = OriginLink{URL: "https://example.com/@a"}
		newsItem.StateID = NewsItemStateMuted

		require.True(t, newsItem.AddReference(OriginLink{Type: OriginTypeReply, URL: "https://example.com/@b"}))
		require.Equal(t, NewsItemStateMuted, newsItem.StateID)
	})

	t.Run("a non-reply reference leaves the state alone", func(t *testing.T) {
		newsItem := NewNewsItem()
		newsItem.Origin = OriginLink{URL: "https://example.com/@a"}
		newsItem.StateID = NewsItemStateRead

		require.True(t, newsItem.AddReference(OriginLink{Type: OriginTypeLike, URL: "https://example.com/@b"}))
		require.Equal(t, NewsItemStateRead, newsItem.StateID)
	})

	t.Run("an empty reference is refused by an item with an empty origin", func(t *testing.T) {

		// Both URLs are empty, so the reference "equals" the origin
		newsItem := NewNewsItem()
		require.False(t, newsItem.AddReference(OriginLink{}))
		require.Empty(t, newsItem.References)
	})

	t.Run("a nil reference list is appended to safely", func(t *testing.T) {
		newsItem := NewsItem{}
		require.True(t, newsItem.AddReference(OriginLink{URL: "https://example.com/@a"}))
		require.Len(t, newsItem.References, 1)
	})

	t.Run("an origin with only a FollowingID is not replaced", func(t *testing.T) {
		followingID := primitive.NewObjectID()
		newsItem := NewNewsItem()
		newsItem.Origin = OriginLink{FollowingID: followingID}

		require.True(t, newsItem.AddReference(OriginLink{URL: "https://example.com/@a"}))
		require.Equal(t, followingID, newsItem.Origin.FollowingID)
		require.Empty(t, newsItem.Origin.URL)
	})
}

// TestNewsItem_Toot confirms the status fields, and that the create date stands in for a missing publish date.
func TestNewsItem_Toot(t *testing.T) {

	newsItem := NewsItem{
		NewsItemID:  objectID("0123456789abcdef01234567"),
		URL:         "https://remote.example/notes/1",
		PublishDate: 1_700_000_000,
		Origin:      OriginLink{URL: "https://remote.example/@alice", Label: "Alice", IconURL: "https://remote.example/alice.png"},
		Response:    id.Map{vocab.ActivityTypeLike: primitive.NewObjectID()},
	}
	newsItem.CreateDate = 1_600_000_000_000

	status := newsItem.Toot("https://local.example")

	require.Equal(t, "0123456789abcdef01234567", status.ID)
	require.Equal(t, "https://remote.example/notes/1", status.URI)
	require.Equal(t, "https://remote.example/notes/1", status.URL)
	require.Equal(t, "2023-11-14T22:13:20.000Z", status.CreatedAt)
	require.Equal(t, "public", status.Visibility)
	require.True(t, status.Favourited)
	require.False(t, status.Reblogged)
	require.NotNil(t, status.MediaAttachments)
	require.Empty(t, status.MediaAttachments)

	require.Equal(t, EncodeRemoteAccountID("https://remote.example/@alice"), status.Account.ID)
	require.Equal(t, "alice", status.Account.Username)
	require.Equal(t, "alice@remote.example", status.Account.Acct)
	require.Equal(t, "Alice", status.Account.DisplayName)
	require.Equal(t, "https://remote.example/alice.png", status.Account.Avatar)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, status.Account.Header)

	// With no publish date, the millisecond create date is used
	newsItem.PublishDate = 0
	newsItem.Response = id.Map{vocab.ActivityTypeAnnounce: primitive.NewObjectID()}
	status = newsItem.Toot("https://local.example")

	require.Equal(t, "2020-09-13T12:26:40.000Z", status.CreatedAt)
	require.False(t, status.Favourited)
	require.True(t, status.Reblogged)

	// The zero value falls all the way back to the Unix epoch
	status = NewsItem{}.Toot("")
	require.Equal(t, "1970-01-01T00:00:00.000Z", status.CreatedAt)
	require.Equal(t, "000000000000000000000000", status.ID)
	require.Equal(t, "u_", status.Account.ID)
	require.Equal(t, MastodonDefaultAvatarPath, status.Account.Avatar)
}
