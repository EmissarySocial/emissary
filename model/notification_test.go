package model

import (
	"math"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNotification verifies that every Notification property round-trips through the schema
func TestNotification(t *testing.T) {

	notification := NewNotification()

	s := schema.New(NotificationSchema())

	table := []tableTestItem{
		{"notificationId", "123412341234123412341234", nil},
		{"userId", "123456781234567812345678", nil},
		{"type", NotificationTypeMention, nil},
		{"subtype", NotificationSubtypeNotFollowing, nil},
		{"actor.name", "ACTOR NAME", nil},
		{"actor.emailAddress", "ACTOR@EMAIL.COM", nil},
		{"actor.profileUrl", "https://actor.example/website", nil},
		{"actor.iconUrl", "https://actor.example/photo.jpg", nil},
		{"activityId", "https://remote.example/activity/123", nil},
		{"objectUrl", "https://remote.example/note/456", nil},
		{"objectSummary", "A plain-text summary of the object", nil},
		{"streamId", "123456781234567812345679", nil},
		{"inReplyTo", "https://local.example/stream/789", nil},
	}

	tableTest_Schema(t, &s, &notification, table)
}

// TestNotification_Channels pins the POLICY mapping from notification facts
// (Type, Subtype) to user settings channels
func TestNotification_Channels(t *testing.T) {

	// Every (Type, Subtype) combination is covered here, including the empty-subtype
	// fail-open rule. This is the single source of channel policy.

	table := []struct {
		name     string
		typ      string
		subtype  string
		expected []string
	}{
		{"mention from followed", NotificationTypeMention, NotificationSubtypeFollowing, []string{NotificationChannelMentionFollowing}},
		{"mention from stranger", NotificationTypeMention, NotificationSubtypeNotFollowing, []string{NotificationChannelMentionNotFollowing}},
		{"mention empty subtype treated as following", NotificationTypeMention, "", []string{NotificationChannelMentionFollowing}},
		{"reply from followed (either enables)", NotificationTypeReply, NotificationSubtypeFollowing, []string{NotificationChannelReply, NotificationChannelMentionFollowing}},
		{"reply from stranger (either enables)", NotificationTypeReply, NotificationSubtypeNotFollowing, []string{NotificationChannelReply, NotificationChannelMentionNotFollowing}},
		{"reply empty subtype treated as following", NotificationTypeReply, "", []string{NotificationChannelReply, NotificationChannelMentionFollowing}},
		{"like folds into reaction", NotificationTypeLike, NotificationSubtypeFollowing, []string{NotificationChannelReaction}},
		{"dislike folds into reaction", NotificationTypeDislike, NotificationSubtypeNotFollowing, []string{NotificationChannelReaction}},
		{"announce folds into reaction", NotificationTypeAnnounce, "", []string{NotificationChannelReaction}},
		{"quote from followed surfaces like a reply", NotificationTypeQuote, NotificationSubtypeFollowing, []string{NotificationChannelReply, NotificationChannelMentionFollowing}},
		{"quote from stranger surfaces like a reply", NotificationTypeQuote, NotificationSubtypeNotFollowing, []string{NotificationChannelReply, NotificationChannelMentionNotFollowing}},
		{"quote empty subtype treated as following", NotificationTypeQuote, "", []string{NotificationChannelReply, NotificationChannelMentionFollowing}},
		{"follow", NotificationTypeFollow, NotificationSubtypeNotFollowing, []string{NotificationChannelFollow}},
		{"unknown type maps to nothing", "BOGUS", "", []string{}},
	}

	for _, test := range table {
		t.Run(test.name, func(t *testing.T) {
			notification := NewNotification()
			notification.Type = test.typ
			notification.Subtype = test.subtype
			require.Equal(t, test.expected, notification.Channels())
		})
	}
}

// TestNotification_IsConversation pins the ROUTING rule that decides which app a
// Notification opens
func TestNotification_IsConversation(t *testing.T) {

	// Only DIRECT routes to the Conversations app. Records written before DIRECT existed
	// are typed MENTION and must keep opening the public viewer.

	table := []struct {
		name     string
		typ      string
		expected bool
	}{
		{"direct message routes to Conversations", NotificationTypeDirect, true},
		{"mention routes to the public viewer", NotificationTypeMention, false},
		{"reply routes to the public viewer", NotificationTypeReply, false},
		{"like routes to the public viewer", NotificationTypeLike, false},
		{"follow routes to the public viewer", NotificationTypeFollow, false},
		{"legacy record with no type routes to the public viewer", "", false},
	}

	for _, test := range table {
		t.Run(test.name, func(t *testing.T) {
			notification := NewNotification()
			notification.Type = test.typ
			require.Equal(t, test.expected, notification.IsConversation())
		})
	}
}

// TestNotification_IsEncrypted pins the MLS predicate.  MLS is a DIRECT-only subtype, so a
// FOLLOWING/NOT_FOLLOWING subtype (carried by every other type) must never read as encrypted.
func TestNotification_IsEncrypted(t *testing.T) {

	table := []struct {
		name     string
		subtype  string
		expected bool
	}{
		{"MLS is encrypted", NotificationSubtypeMLS, true},
		{"plaintext is not", NotificationSubtypePlaintext, false},
		{"follow-state subtype is not", NotificationSubtypeFollowing, false},
		{"empty subtype is not", "", false},
	}

	for _, test := range table {
		t.Run(test.name, func(t *testing.T) {
			notification := NewNotification()
			notification.Subtype = test.subtype
			require.Equal(t, test.expected, notification.IsEncrypted())
		})
	}
}

// TestNotification_Channels_Direct guards the single most dangerous omission in this
// file: a DIRECT notification that yields no channels
func TestNotification_Channels_Direct(t *testing.T) {

	// A type falling through Channels() to the default returns NO channels, which makes
	// service.Notification.notify mark it born-read: no unread dot, no SSE, no Web Push.
	// A direct message that silently disappears is worse than a misrouted one.

	// The direct-message channel is the sole authority: no fallback to the mention channels, and
	// no follow-state split (DIRECT's Subtype carries the codec instead).
	expected := []string{NotificationChannelDirectMessage}

	for _, subtype := range []string{NotificationSubtypeMLS, NotificationSubtypePlaintext, ""} {
		notification := NewNotification()
		notification.Type = NotificationTypeDirect
		notification.Subtype = subtype

		require.Equal(t, expected, notification.Channels(), "subtype %q", subtype)
		require.NotEmpty(t, notification.Channels(), "DIRECT must never return zero channels")
	}
}

// TestDefaultNotificationChannels_IncludesDirectMessage pins the decision that direct messages are
// ON by default for new Users.  Existing Users are granted the same channel by upgrade Version29.
func TestDefaultNotificationChannels_IncludesDirectMessage(t *testing.T) {
	require.Contains(t, DefaultNotificationChannels(), NotificationChannelDirectMessage)
}

// TestUserSchema_AllowsEveryNotificationChannel confirms the User schema accepts every
// channel, and writes it into the slice
func TestUserSchema_AllowsEveryNotificationChannel(t *testing.T) {

	// The settings form writes notificationChannels through this schema, so a channel the
	// enum rejects lets a user tick the box and watch the save quietly drop it. See
	// service.LookupProvider for the other half of the pairing.
	s := schema.New(UserSchema())

	for _, channel := range AllNotificationChannels() {
		user := NewUser()
		user.NotificationChannels = nil

		require.NoError(t, s.Set(&user, "notificationChannels.0", channel), "channel %q must be valid in the User schema", channel)

		// Set must GROW the nil slice, not just accept the value -- indexing straight into it would
		// panic on a Set that reported success without writing anything.
		require.Len(t, user.NotificationChannels, 1, "channel %q must be written into the slice", channel)
		require.Equal(t, channel, user.NotificationChannels[0])
	}
}

// TestNotification_MastodonType_Direct guards the other silent-drop default: an unmapped type
// returns "", and handler/mastodon excludes those from the API entirely.
func TestNotification_MastodonType_Direct(t *testing.T) {
	notification := NewNotification()
	notification.Type = NotificationTypeDirect
	require.Equal(t, "mention", notification.MastodonType())
}

// TestNotification_MastodonType_Quote pins that a QUOTE Notification reaches the Mastodon API as Mastodon's own "quote" type
func TestNotification_MastodonType_Quote(t *testing.T) {
	notification := NewNotification()
	notification.Type = NotificationTypeQuote
	require.Equal(t, "quote", notification.MastodonType())
}

// TestNotificationSchema_Types pins that the schema accepts every Notification type, QUOTE included,
// and refuses an unknown one
func TestNotificationSchema_Types(t *testing.T) {

	s := schema.New(NotificationSchema())

	for _, notificationType := range []string{NotificationTypeDirect, NotificationTypeMention, NotificationTypeReply, NotificationTypeQuote, NotificationTypeLike, NotificationTypeDislike, NotificationTypeAnnounce, NotificationTypeFollow} {
		notification := NewNotification()
		require.Nil(t, s.Set(&notification, "type", notificationType), notificationType)
		require.Equal(t, notificationType, notification.Type)
	}

	notification := NewNotification()
	require.NotNil(t, s.Set(&notification, "type", "BOOKMARK"), "an unknown type is refused")
}

// TestNotificationChannels_SourceSweep fails if a NotificationChannel constant is
// declared without being added to AllNotificationChannels()
func TestNotificationChannels_SourceSweep(t *testing.T) {

	// The omission is silent and one-directional: the constant compiles, Channels() can
	// return it, but the User schema's enum rejects it, so the settings form refuses a
	// value the rest of the code considers legitimate.
	declaration := regexp.MustCompile(`(?m)^const (NotificationChannel[A-Za-z0-9]+) = "([A-Z_]+)"`)

	all := AllNotificationChannels()

	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	found := 0

	for _, entry := range entries {

		if entry.IsDir() {
			continue
		}

		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}

		source, err := os.ReadFile(entry.Name())
		require.NoError(t, err, entry.Name())

		for _, match := range declaration.FindAllStringSubmatch(string(source), -1) {
			found++
			require.Contains(t, all, match[2],
				"constant %s is not listed in AllNotificationChannels(); the User schema enum will reject it", match[1])
		}
	}

	// If the sweep finds nothing, the regex has drifted from the code, not the reverse.
	require.Positive(t, found, "expected to find at least one NotificationChannel constant")
	require.Len(t, all, found, "AllNotificationChannels() must list every declared channel, and nothing else")
}

// TestNotificationChannels_DefaultsAreASubset confirms every default channel is a
// channel the schema will accept
func TestNotificationChannels_DefaultsAreASubset(t *testing.T) {

	all := AllNotificationChannels()

	for _, channel := range DefaultNotificationChannels() {
		require.Contains(t, all, channel, "default channel %q is not a valid channel", channel)
	}
}

// TestNewNotification confirms a new Notification is unread, with a fresh ID and an empty actor.
func TestNewNotification(t *testing.T) {

	first := NewNotification()
	second := NewNotification()

	require.False(t, first.NotificationID.IsZero())
	require.NotEqual(t, first.NotificationID, second.NotificationID)
	require.Equal(t, int64(math.MaxInt64), first.ReadDate)
	require.True(t, first.NotRead())
	require.True(t, first.Actor.IsEmpty())
	require.Empty(t, first.Type)
	require.True(t, first.StreamID.IsZero())
}

// TestNotification_Fields pins the projection used when notifications are listed.
func TestNotification_Fields(t *testing.T) {

	expected := []string{"_id", "userId", "type", "subtype", "actor", "activityId", "objectUrl", "objectSummary", "streamId", "inReplyTo", "readDate", "createDate"}

	require.Equal(t, expected, NotificationFields())
	require.Equal(t, expected, Notification{}.Fields())
}

// TestNotification_ID confirms ID returns the hex form of the NotificationID.
func TestNotification_ID(t *testing.T) {
	require.Equal(t, "0123456789abcdef01234567", Notification{NotificationID: objectID("0123456789abcdef01234567")}.ID())
	require.Equal(t, "000000000000000000000000", Notification{}.ID())
}

// TestNotification_AccessLister confirms a Notification has one state, no author, and belongs only to its recipient.
func TestNotification_AccessLister(t *testing.T) {

	ownerID := objectID("0123456789abcdef01234567")
	notification := Notification{UserID: ownerID, Actor: PersonLink{UserID: primitive.NewObjectID()}}

	require.Equal(t, "default", notification.State())

	// The actor who caused the notification is not its author
	require.False(t, notification.IsAuthor(ownerID))
	require.False(t, notification.IsAuthor(notification.Actor.UserID))
	require.False(t, notification.IsAuthor(primitive.NilObjectID))

	require.True(t, notification.IsMyself(ownerID))
	require.False(t, notification.IsMyself(notification.Actor.UserID))
	require.False(t, notification.IsMyself(primitive.NilObjectID))
	require.False(t, (&Notification{}).IsMyself(primitive.NilObjectID), "a zero ID never matches, even a zero owner")

	require.Equal(t, Permissions{}, notification.RolesToGroupIDs())
	require.Equal(t, Permissions{MagicGroupIDAnonymous, MagicGroupIDAuthenticated}, notification.RolesToGroupIDs(MagicRoleAnonymous, MagicRoleAuthenticated))
	require.Equal(t, Permissions{ownerID, ownerID}, notification.RolesToGroupIDs(MagicRoleMyself, MagicRoleAuthor))
	require.Equal(t, Permissions{}, notification.RolesToGroupIDs(MagicRoleOwner, "editor"))
	require.Equal(t, Permissions{}, (&Notification{}).RolesToGroupIDs(MagicRoleMyself))

	require.Empty(t, notification.RolesToPrivilegeIDs())
	require.Empty(t, notification.RolesToPrivilegeIDs(MagicRoleMyself, "editor"))
}

// TestNotification_IsRead confirms read status follows ReadDate alone, with MaxInt64 as "unread".
func TestNotification_IsRead(t *testing.T) {

	// check defines one ReadDate and the read status it yields
	check := func(name string, readDate int64, wantRead bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			notification := Notification{ReadDate: readDate}
			require.Equal(t, wantRead, notification.IsRead())
			require.Equal(t, !wantRead, notification.NotRead())
		})
	}

	check("MaxInt64 is unread", math.MaxInt64, false)
	check("one second short of MaxInt64 is read", math.MaxInt64-1, true)
	check("a real timestamp is read", 1_700_000_000, true)
	check("a negative timestamp is read", -1, true)

	// A struct built without the constructor has ReadDate 0, which reads as "read"
	check("the zero value is read", 0, true)
}

// TestNotification_MarkRead confirms an unread Notification is stamped once and a read one is left alone.
func TestNotification_MarkRead(t *testing.T) {

	notification := NewNotification()

	before := time.Now().Unix()
	require.True(t, notification.MarkRead())
	after := time.Now().Unix()

	require.GreaterOrEqual(t, notification.ReadDate, before)
	require.LessOrEqual(t, notification.ReadDate, after)
	require.True(t, notification.IsRead())

	// A second call changes nothing and keeps the original date
	notification.ReadDate = 1_600_000_000
	require.False(t, notification.MarkRead())
	require.Equal(t, int64(1_600_000_000), notification.ReadDate)

	// The zero value already counts as read
	zero := Notification{}
	require.False(t, zero.MarkRead())
	require.Zero(t, zero.ReadDate)
}

// TestNotification_MarkUnread confirms a read Notification returns to the MaxInt64 sentinel.
func TestNotification_MarkUnread(t *testing.T) {

	notification := Notification{ReadDate: 1_600_000_000}

	require.True(t, notification.MarkUnread())
	require.Equal(t, int64(math.MaxInt64), notification.ReadDate)
	require.True(t, notification.NotRead())

	// A second call changes nothing
	require.False(t, notification.MarkUnread())
	require.Equal(t, int64(math.MaxInt64), notification.ReadDate)

	// The zero value counts as read, so it can be marked unread
	zero := Notification{}
	require.True(t, zero.MarkUnread())
	require.Equal(t, int64(math.MaxInt64), zero.ReadDate)
}

// TestNotification_SetState confirms READ and UNREAD run their Mark methods and other names change nothing.
func TestNotification_SetState(t *testing.T) {

	notification := NewNotification()

	notification.SetState("READ")
	require.True(t, notification.IsRead())

	notification.SetState("UNREAD")
	require.True(t, notification.NotRead())

	// Unknown, empty, and differently-cased names are ignored in either direction
	for _, stateID := range []string{"", "read", "Read", "MUTED", "NEW-REPLIES", " READ"} {
		notification.SetState(stateID)
		require.True(t, notification.NotRead(), "state %q", stateID)
	}

	notification.SetState("READ")

	for _, stateID := range []string{"", "unread", "Unread", "BOGUS"} {
		notification.SetState(stateID)
		require.True(t, notification.IsRead(), "state %q", stateID)
	}
}

// TestNotification_GetRank confirms the rank is the create date, in milliseconds.
func TestNotification_GetRank(t *testing.T) {
	notification := Notification{}
	notification.CreateDate = 1_700_000_000_123
	require.Equal(t, int64(1_700_000_000_123), notification.GetRank())
	require.Zero(t, Notification{}.GetRank())
}

// TestNotification_MastodonType confirms every Notification type maps to its Mastodon name, or to "" when it has none.
func TestNotification_MastodonType(t *testing.T) {

	expected := map[string]string{
		NotificationTypeDirect:   "mention",
		NotificationTypeMention:  "mention",
		NotificationTypeReply:    "mention",
		NotificationTypeLike:     "favourite",
		NotificationTypeAnnounce: "reblog",
		NotificationTypeQuote:    "quote",
		NotificationTypeFollow:   "follow",

		// These have no Mastodon equivalent, so the API omits them
		NotificationTypeDislike: "",
		"":                      "",
		"BOGUS":                 "",
		"like":                  "",
	}

	for notificationType, want := range expected {
		require.Equal(t, want, Notification{Type: notificationType}.MastodonType(), "type %q", notificationType)
	}
}

// TestNotification_Channels_UnknownType confirms an unmapped type yields an empty, non-nil list.
func TestNotification_Channels_UnknownType(t *testing.T) {

	for _, notificationType := range []string{"", "BOGUS", "like"} {
		channels := Notification{Type: notificationType}.Channels()
		require.NotNil(t, channels, "type %q", notificationType)
		require.Empty(t, channels, "type %q", notificationType)
	}
}

// TestNotification_Toot confirms the Mastodon notification is built from the ID, type, create date and actor.
func TestNotification_Toot(t *testing.T) {

	notification := Notification{
		NotificationID: objectID("0123456789abcdef01234567"),
		Type:           NotificationTypeLike,
		Actor: PersonLink{
			Name:       "Alice",
			Username:   "@alice@remote.example",
			ProfileURL: "https://remote.example/@alice",
			IconURL:    "https://remote.example/alice.png",
		},
	}
	notification.CreateDate = 1_700_000_000_123

	result := notification.Toot("https://local.example")

	require.Equal(t, "0123456789abcdef01234567", result.ID)
	require.Equal(t, "favourite", result.Type)
	require.Equal(t, "2023-11-14T22:13:20.123Z", result.CreatedAt)
	require.Equal(t, EncodeRemoteAccountID("https://remote.example/@alice"), result.Account.ID)
	require.Equal(t, "alice", result.Account.Username)
	require.Equal(t, "alice@remote.example", result.Account.Acct)
	require.Equal(t, "Alice", result.Account.DisplayName)
	require.Equal(t, "https://remote.example/alice.png", result.Account.Avatar)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, result.Account.Header)

	// The zero value has no Mastodon type and dates from the Unix epoch
	result = Notification{}.Toot("")
	require.Equal(t, "000000000000000000000000", result.ID)
	require.Empty(t, result.Type)
	require.Equal(t, "1970-01-01T00:00:00.000Z", result.CreatedAt)
	require.Equal(t, "u_", result.Account.ID)
}
