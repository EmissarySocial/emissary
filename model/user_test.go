package model

import (
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/delta"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestUserSchema confirms that every schema-exposed User property can be set and read
// through the schema round-trip.
func TestUserSchema(t *testing.T) {

	s := schema.New(UserSchema())
	user := NewUser()

	tests := []tableTestItem{
		{"userId", "000000000000000000000001", nil},
		{"groupIds.0", "000000000000000000000002", nil},
		{"groupIds.1", "000000000000000000000003", nil},
		{"groupIds.2", "000000000000000000000004", nil},
		{"iconId", "000000000000000000000005", nil},
		{"imageId", "000000000000000000000006", nil},
		{"displayName", "USER", nil},
		{"statusMessage", "STATUS", nil},
		{"location", "LOCATION", nil},
		{"links.0.name", "LINK 1", nil},
		{"links.0.profileUrl", "https://profile.url", nil},
		{"profileUrl", "http://profile.url", nil},
		{"emailAddress", "email@address.url", nil},
		{"username", "USERNAME", nil},
		{"locale", "en-us", nil},
		{"stateId", "STATE", nil},
		{"signupNote", "LetMeInBro", nil},
		{"followerCount", "1", 1},
		{"followingCount", "2", 2},
		{"ruleCount", "3", 3},
		{"isPublic", "true", true},
		{"isBridgeBluesky", "true", true},
		{"isOwner", "true", true},
		{"isPrimary", "true", true},
		{"isIndexable", "true", true},
		{"inboxTemplate", "INBOX", nil},
		{"outboxTemplate", "OUTBOX", nil},
		{"hashtags.0", "HEy", nil},
		{"hashtags.1", "ThErE", nil},
		{"hashtags.2", "bItChEs", nil},
		{"notificationChannels.0", NotificationChannelFollow, nil},
		{"notificationChannels.1", NotificationChannelReaction, nil},
		{"movedTo", "https://moved.example/newhome", nil},
		{"data.ABC", "DATA-ABC", nil},
		{"data.XYZ", "DATA-XYZ", nil},
		{"mapIds.federated", "fed-id-123", nil},
	}

	tableTest_Schema(t, &s, &user, tests)

	//TODO: Include DefaultAllow?

}

// TestUser_NotificationDefaults pins the locked design for a new User's channels
func TestUser_NotificationDefaults(t *testing.T) {

	// Conversational channels (direct messages, mentions, replies) start enabled;
	// ambient ones (followers, reactions) start off.
	user := NewUser()

	require.Equal(t, sliceof.String{
		NotificationChannelDirectMessage,
		NotificationChannelMentionFollowing,
		NotificationChannelMentionNotFollowing,
		NotificationChannelReply,
	}, user.NotificationChannels)
}

// TestUser_NotificationEnabled pins the intersection test, including the locked rule
// that an EMPTY slice means "everything off".
func TestUser_NotificationEnabled(t *testing.T) {

	user := NewUser()

	// Defaults: mention/reply channels are on, follow/reaction are off
	require.True(t, user.NotificationEnabled([]string{NotificationChannelReply}))
	require.True(t, user.NotificationEnabled([]string{NotificationChannelMentionFollowing}))
	require.False(t, user.NotificationEnabled([]string{NotificationChannelFollow}))
	require.False(t, user.NotificationEnabled([]string{NotificationChannelReaction}))

	// "Either enables it": any overlapping channel is enough
	require.True(t, user.NotificationEnabled([]string{NotificationChannelReaction, NotificationChannelReply}))

	// Empty channels on the notification side match nothing
	require.False(t, user.NotificationEnabled(nil))

	// Empty settings mean everything off — no push, no dot, no SSE
	user.NotificationChannels = sliceof.String{}
	require.False(t, user.NotificationEnabled([]string{NotificationChannelReply}))
	require.False(t, user.NotificationEnabled([]string{NotificationChannelMentionFollowing}))
}

// TestUserJSONLD confirms that User satisfies the JSONLDGetter interface
func TestUserJSONLD(t *testing.T) {
	user := NewUser()
	getter := any(user).(JSONLDGetter)
	require.NotNil(t, getter.GetJSONLD())
}

// TestUser_CalcProfileFingerprint pins the change-detection contract that drives
// profile federation (PROFILE-UPDATE-FEDERATION.md D-2)
func TestUser_CalcProfileFingerprint(t *testing.T) {

	// Identical profiles hash identically, every field visible in GetJSONLD flips the
	// fingerprint, and fields outside the actor document never do -- otherwise
	// login-adjacent saves would spam followers with ActivityPub Updates.
	newTestUser := func() User {
		user := NewUser()
		user.UserID = primitive.NilObjectID // pin the ID so every call builds the same document
		user.ProfileURL = "https://example.com/@000000000000000000000001"
		user.Username = "alice"
		user.DisplayName = "Alice"
		return user
	}

	baseline, err := newTestUser().CalcProfileFingerprint()
	require.Nil(t, err)
	require.Len(t, baseline, 64, "fingerprint must be a full hex SHA-256")

	// Stability: the same profile always produces the same fingerprint
	again, err := newTestUser().CalcProfileFingerprint()
	require.Nil(t, err)
	require.Equal(t, baseline, again)

	// changes asserts that a mutation ALTERS the fingerprint (the field is in the actor document)
	changes := func(name string, mutate func(*User)) {
		t.Helper()
		user := newTestUser()
		mutate(&user)
		result, err := user.CalcProfileFingerprint()
		require.Nil(t, err)
		require.NotEqual(t, baseline, result, "field %q should change the fingerprint", name)
	}

	// same asserts that a mutation does NOT alter the fingerprint (the field is not federated)
	same := func(name string, mutate func(*User)) {
		t.Helper()
		user := newTestUser()
		mutate(&user)
		result, err := user.CalcProfileFingerprint()
		require.Nil(t, err)
		require.Equal(t, baseline, result, "field %q must not change the fingerprint", name)
	}

	iconID, err := primitive.ObjectIDFromHex("507f1f77bcf86cd799439011")
	require.Nil(t, err)

	// Fields peers can see -> fingerprint changes -> an Update federates
	changes("displayName", func(u *User) { u.DisplayName = "Bob" })
	changes("username", func(u *User) { u.Username = "bob" })
	changes("statusMessage", func(u *User) { u.StatusMessage = "Hello, fediverse" })
	changes("profileUrl", func(u *User) { u.ProfileURL = "https://example.com/@000000000000000000000002" })
	changes("iconId", func(u *User) { u.IconID = iconID })
	changes("imageId", func(u *User) { u.ImageID = iconID })
	changes("hashtags", func(u *User) { u.Hashtags = sliceof.String{"golang"} })
	changes("links", func(u *User) {
		u.Links = sliceof.NewObject[PersonLink]()
		u.Links = append(u.Links, PersonLink{Name: "Blog", ProfileURL: "https://blog.example.com"})
	})
	changes("isIndexable", func(u *User) { u.IsIndexable.Set(true) })

	// Fields peers can NOT see -> fingerprint unchanged -> no Update on login-adjacent
	// saves. location and isPublic are deliberate: neither appears in GetJSONLD today,
	// and isPublic affects only the Update's ADDRESSING.
	same("password", func(u *User) { u.Password = "$2a$12$hashhashhash" })
	same("passwordReset", func(u *User) { u.PasswordReset = PasswordReset{AuthCode: "abc123", ExpireDate: 999} })
	same("emailAddress", func(u *User) { u.EmailAddress = "alice@example.com" })
	same("followerCount", func(u *User) { u.FollowerCount = 42 })
	same("followingCount", func(u *User) { u.FollowingCount = 7 })
	same("ruleCount", func(u *User) { u.RuleCount = 3 })
	same("groupIds", func(u *User) { u.GroupIDs = append(u.GroupIDs, iconID) })
	same("location", func(u *User) { u.Location = "Underground Bunker" })
	same("isPublic", func(u *User) { u.IsPublic = true })
	same("profileFingerprint", func(u *User) { u.ProfileFingerprint = "feedface" })
}

// TestUser_HashedPasswordAccessors pins the steranko.User contract: dumb accessors
// that store and return the value EXACTLY as given
func TestUser_HashedPasswordAccessors(t *testing.T) {

	// They must only ever receive already-hashed values (see service.SetPassword). Any
	// transformation here would make steranko's own hash writes double-process.
	user := NewUser()

	user.SetHashedPassword("$2a$12$not-really-a-hash-but-stored-verbatim")
	require.Equal(t, "$2a$12$not-really-a-hash-but-stored-verbatim", user.Password)
	require.Equal(t, "$2a$12$not-really-a-hash-but-stored-verbatim", user.GetHashedPassword())
}

// TestUser_RepresentsDomain verifies that only a live owner flagged primary represents the domain
func TestUser_RepresentsDomain(t *testing.T) {

	newUser := func(isOwner bool, isPrimary bool) User {
		user := NewUser()
		user.IsOwner = isOwner
		user.IsPrimary = isPrimary
		return user
	}

	require.True(t, newUser(true, true).RepresentsDomain())
	require.False(t, newUser(true, false).RepresentsDomain(), "an owner who is not primary")
	require.False(t, newUser(false, true).RepresentsDomain(), "a primary flag on a User who is not an owner")
	require.False(t, newUser(false, false).RepresentsDomain())
	require.False(t, User{}.RepresentsDomain(), "an empty User")

	// RULE: A deleted User represents nobody, even with both flags set
	deleted := newUser(true, true)
	deleted.SetDeleted("test")
	require.False(t, deleted.RepresentsDomain())
}

// TestUser_IndieAuthMe verifies that only the public primary user gets a `me`
func TestUser_IndieAuthMe(t *testing.T) {

	const profileURL = "https://example.com/@000000000000000000000001"

	newUser := func(isPrimary bool, isPublic bool) User {
		user := NewUser()
		user.IsOwner = true
		user.IsPrimary = isPrimary
		user.IsPublic = isPublic
		user.ProfileURL = profileURL
		return user
	}

	require.Equal(t, profileURL, newUser(true, true).IndieAuthMe())
	require.Empty(t, newUser(true, false).IndieAuthMe(), "a non-public profile answers 404, so no client could confirm it")
	require.Empty(t, newUser(false, true).IndieAuthMe(), "an owner who is not primary")
	require.Empty(t, User{}.IndieAuthMe())

	demoted := newUser(true, true)
	demoted.IsOwner = false
	require.Empty(t, demoted.IndieAuthMe(), "a primary flag on a User who is not an owner")

	deleted := newUser(true, true)
	deleted.SetDeleted("test")
	require.Empty(t, deleted.IndieAuthMe())
}

// TestUser_SummaryCarriesPrimary verifies that the summary the admin user list reads names the primary user
func TestUser_SummaryCarriesPrimary(t *testing.T) {

	user := NewUser()
	require.False(t, user.Summary().IsPrimary)

	user.IsPrimary = true
	require.True(t, user.Summary().IsPrimary)
	require.Contains(t, UserSummaryFields(), "isPrimary")
}

// TestUser_PrimaryStaysOutOfTheActor verifies that the primary flag is not published, so changing it
// federates no profile Update
func TestUser_PrimaryStaysOutOfTheActor(t *testing.T) {

	user := NewUser()
	user.Username = "sarah"
	before, err := user.CalcProfileFingerprint()
	require.NoError(t, err)

	user.IsOwner = true
	user.IsPrimary = true
	after, err := user.CalcProfileFingerprint()
	require.NoError(t, err)

	require.Equal(t, before, after)
}

// TestNewUser confirms a new User has a fresh ID, default notification settings, and empty, non-nil collections.
func TestNewUser(t *testing.T) {

	first := NewUser()
	second := NewUser()

	require.False(t, first.UserID.IsZero())
	require.NotEqual(t, first.UserID, second.UserID)
	require.NotNil(t, first.MapIDs)
	require.NotNil(t, first.GroupIDs)
	require.NotNil(t, first.Links)
	require.NotNil(t, first.Data)
	require.Empty(t, first.GroupIDs)
	require.Empty(t, first.Links)
	require.Equal(t, DefaultNotificationChannels(), first.NotificationChannels)
	require.Equal(t, NotificationEmailHoursDefault, first.NotificationEmailHours)
	require.False(t, first.IsOwner)
	require.False(t, first.IsPublic)
	require.Empty(t, first.StateID)

	// Each User gets its own channel list, so editing one does not edit another
	first.NotificationChannels[0] = "CHANGED"
	require.NotEqual(t, "CHANGED", second.NotificationChannels[0])
}

// TestUser_ID confirms ID returns the hex form of the UserID.
func TestUser_ID(t *testing.T) {
	user := User{UserID: objectID("0123456789abcdef01234567")}
	require.Equal(t, "0123456789abcdef01234567", user.ID())
	require.Equal(t, "000000000000000000000000", (&User{}).ID())
}

// TestUser_PersonLink confirms the link includes the User's identity, inbox and icon.
func TestUser_PersonLink(t *testing.T) {

	user := User{
		UserID:       objectID("0123456789abcdef01234567"),
		DisplayName:  "Alice",
		Username:     "alice",
		ProfileURL:   "https://local.example/@alice",
		EmailAddress: "alice@local.example",
		IconID:       objectID("111111111111111111111111"),
	}

	require.Equal(t, PersonLink{
		UserID:       objectID("0123456789abcdef01234567"),
		Name:         "Alice",
		Username:     "alice",
		ProfileURL:   "https://local.example/@alice",
		InboxURL:     "https://local.example/@alice/pub/inbox",
		EmailAddress: "alice@local.example",
		IconURL:      "https://local.example/@alice/attachments/111111111111111111111111",
	}, user.PersonLink())

	// The zero value yields an empty link, with no inbox and no icon
	require.Equal(t, PersonLink{}, User{}.PersonLink())
}

// TestUser_Summary confirms the summary copies the seven fields it lists and nothing else.
func TestUser_Summary(t *testing.T) {

	user := User{
		UserID:       objectID("0123456789abcdef01234567"),
		DisplayName:  "Alice",
		Username:     "alice",
		EmailAddress: "alice@local.example",
		IconID:       objectID("111111111111111111111111"),
		ProfileURL:   "https://local.example/@alice",
		IsPrimary:    true,
		Password:     "hashed",
		IsOwner:      true,
	}

	require.Equal(t, UserSummary{
		UserID:       objectID("0123456789abcdef01234567"),
		DisplayName:  "Alice",
		Username:     "alice",
		EmailAddress: "alice@local.example",
		IconID:       objectID("111111111111111111111111"),
		ProfileURL:   "https://local.example/@alice",
		IsPrimary:    true,
	}, user.Summary())

	require.Equal(t, UserSummary{}, User{}.Summary())
}

// TestUser_Groups confirms membership checks, and that adding and removing a group are both idempotent.
func TestUser_Groups(t *testing.T) {

	group1 := primitive.NewObjectID()
	group2 := primitive.NewObjectID()
	group3 := primitive.NewObjectID()

	user := NewUser()

	require.False(t, user.IsGroupMember())
	require.False(t, user.IsGroupMember(group1))

	user.AddGroup(group1)
	user.AddGroup(group2)
	user.AddGroup(group1)
	require.Equal(t, id.Slice{group1, group2}, user.GroupIDs, "a group is added only once")

	require.True(t, user.IsGroupMember(group1))
	require.True(t, user.IsGroupMember(group3, group2), "any one match is enough")
	require.False(t, user.IsGroupMember(group3))
	require.False(t, user.IsGroupMember(), "no groups to check means no match")
	require.False(t, user.IsGroupMember(primitive.NilObjectID))

	user.AddGroup(group3)
	require.Equal(t, id.Slice{group1, group2, group3}, user.GroupIDs)

	// Removing from the middle, the end, and the start keeps the order of the rest
	user.RemoveGroup(group2)
	require.Equal(t, id.Slice{group1, group3}, user.GroupIDs)

	user.RemoveGroup(group2)
	require.Equal(t, id.Slice{group1, group3}, user.GroupIDs, "removing an absent group changes nothing")

	user.RemoveGroup(group3)
	require.Equal(t, id.Slice{group1}, user.GroupIDs)

	user.RemoveGroup(group1)
	require.Empty(t, user.GroupIDs)

	user.RemoveGroup(group1)
	require.Empty(t, user.GroupIDs)

	// A User with a nil group list is safe to read and to write
	zero := User{}
	require.False(t, zero.IsGroupMember(group1))
	require.NotPanics(t, func() { zero.RemoveGroup(group1) })
	zero.AddGroup(group1)
	require.Equal(t, id.Slice{group1}, zero.GroupIDs)

	// The zero ID can be added like any other, and it is the anonymous group
	zero.AddGroup(primitive.NilObjectID)
	require.True(t, zero.IsGroupMember(MagicGroupIDAnonymous))
}

// TestUser_RemoveGroup_OnlyFirstDuplicate confirms one call removes one entry when the list has duplicates.
func TestUser_RemoveGroup_OnlyFirstDuplicate(t *testing.T) {

	group := primitive.NewObjectID()
	other := primitive.NewObjectID()
	user := User{GroupIDs: id.Slice{group, other, group}}

	user.RemoveGroup(group)

	require.Equal(t, id.Slice{other, group}, user.GroupIDs)
	require.True(t, user.IsGroupMember(group))
}

// TestUser_SterankoAccessors confirms the username and state accessors read and write their fields as given.
func TestUser_SterankoAccessors(t *testing.T) {

	user := NewUser()

	user.SetUsername("alice")
	require.Equal(t, "alice", user.GetUsername())
	require.Equal(t, "alice", user.Username)

	// Nothing is normalized or validated here
	user.SetUsername("  Mixed Case@Example  ")
	require.Equal(t, "  Mixed Case@Example  ", user.GetUsername())

	user.SetUsername("")
	require.Empty(t, user.GetUsername())

	// SetState writes StateID, but State always reports "default"
	user.SetState("suspended")
	require.Equal(t, "suspended", user.StateID)
	require.Equal(t, "default", user.State())

	user.SetState("")
	require.Empty(t, user.StateID)
	require.Equal(t, "default", user.State())
}

// TestUser_AccessLister confirms a User has no author and is "myself" only to its own ID.
func TestUser_AccessLister(t *testing.T) {

	userID := objectID("0123456789abcdef01234567")
	user := User{UserID: userID}

	require.False(t, user.IsAuthor(userID))
	require.False(t, user.IsAuthor(primitive.NilObjectID))

	require.True(t, user.IsMyself(userID))
	require.False(t, user.IsMyself(primitive.NewObjectID()))
	require.False(t, user.IsMyself(primitive.NilObjectID))
	require.False(t, (&User{}).IsMyself(primitive.NilObjectID), "a zero ID never matches, even a zero User")

	require.Equal(t, Permissions{}, user.RolesToGroupIDs())
	require.Equal(t, Permissions{MagicGroupIDAnonymous, MagicGroupIDAuthenticated}, user.RolesToGroupIDs(MagicRoleAnonymous, MagicRoleAuthenticated))
	require.Equal(t, Permissions{userID, userID}, user.RolesToGroupIDs(MagicRoleMyself, MagicRoleAuthor))
	require.Equal(t, Permissions{}, user.RolesToGroupIDs(MagicRoleOwner, "editor"))
	require.Equal(t, Permissions{}, (&User{}).RolesToGroupIDs(MagicRoleMyself))

	// The User's own groups play no part
	user.GroupIDs = id.Slice{primitive.NewObjectID()}
	require.Equal(t, Permissions{}, user.RolesToGroupIDs("editor"))

	require.Empty(t, user.RolesToPrivilegeIDs())
	require.Empty(t, user.RolesToPrivilegeIDs(MagicRoleMyself, "editor"))
}

// TestUser_ActivityPubURLs confirms every endpoint is the profile URL plus a fixed suffix, or empty without one.
func TestUser_ActivityPubURLs(t *testing.T) {

	user := User{ProfileURL: "https://local.example/@alice"}

	require.Equal(t, "https://local.example/@alice", user.ActivityPubURL())
	require.Equal(t, "https://local.example/@alice/pub/inbox", user.ActivityPubInboxURL())
	require.Equal(t, "https://local.example/@alice/pub/outbox", user.ActivityPubOutboxURL())
	require.Equal(t, "https://local.example/@alice/pub/following", user.ActivityPubFollowingURL())
	require.Equal(t, "https://local.example/@alice/pub/followers", user.ActivityPubFollowersURL())
	require.Equal(t, "https://local.example/@alice/pub/inbox/direct-messages", user.ActivityPubInboxURL_DirectMessages())
	require.Equal(t, "https://local.example/@alice/pub/inbox/direct-messages/mls", user.ActivityPubInboxURL_DirectMessages_MLS())
	require.Equal(t, "https://local.example/@alice/pub/featured", user.ActivityPubFeaturedURL())
	require.Equal(t, "https://local.example/@alice/pub/keyPackages", user.ActivityPubKeyPackagesURL())
	require.Equal(t, "https://local.example/@alice/pub/liked", user.ActivityPubLikedURL())
	require.Equal(t, "https://local.example/@alice#main-key", user.ActivityPubPublicKeyURL())
	require.Equal(t, "https://local.example/@alice/pub/replies", user.ActivityPubRepliesURL())
	require.Equal(t, "https://local.example/@alice/feed?type=json", user.JSONFeedURL())

	// The event streams hang off the host, under "@me", not off the profile
	require.Equal(t, "https://local.example/@me/sse/inbox", user.ActivityPubSSEEndpoint_Inbox())
	require.Equal(t, "https://local.example/@me/sse/inbox/direct-messages", user.ActivityPubSSEEndpoint_Inbox_DirectMessages())
	require.Equal(t, "https://local.example/@me/sse/inbox/direct-messages/mls", user.ActivityPubSSEEndpoint_Inbox_DirectMessages_MLS())

	// With no profile URL, every endpoint is empty
	zero := User{}

	for name, endpoint := range map[string]func() string{
		"ActivityPubURL":                                  zero.ActivityPubURL,
		"ActivityPubInboxURL":                             zero.ActivityPubInboxURL,
		"ActivityPubOutboxURL":                            zero.ActivityPubOutboxURL,
		"ActivityPubFollowingURL":                         zero.ActivityPubFollowingURL,
		"ActivityPubFollowersURL":                         zero.ActivityPubFollowersURL,
		"ActivityPubInboxURL_DirectMessages":              zero.ActivityPubInboxURL_DirectMessages,
		"ActivityPubInboxURL_DirectMessages_MLS":          zero.ActivityPubInboxURL_DirectMessages_MLS,
		"ActivityPubFeaturedURL":                          zero.ActivityPubFeaturedURL,
		"ActivityPubKeyPackagesURL":                       zero.ActivityPubKeyPackagesURL,
		"ActivityPubLikedURL":                             zero.ActivityPubLikedURL,
		"ActivityPubPublicKeyURL":                         zero.ActivityPubPublicKeyURL,
		"ActivityPubRepliesURL":                           zero.ActivityPubRepliesURL,
		"JSONFeedURL":                                     zero.JSONFeedURL,
		"ActivityPubSSEEndpoint_Inbox":                    zero.ActivityPubSSEEndpoint_Inbox,
		"ActivityPubSSEEndpoint_Inbox_DirectMessages":     zero.ActivityPubSSEEndpoint_Inbox_DirectMessages,
		"ActivityPubSSEEndpoint_Inbox_DirectMessages_MLS": zero.ActivityPubSSEEndpoint_Inbox_DirectMessages_MLS,
		"ActivityPubIconURL":                              zero.ActivityPubIconURL,
		"ActivityPubImageURL":                             zero.ActivityPubImageURL,
	} {
		require.Empty(t, endpoint(), name)
	}
}

// TestUser_ActivityPubImageURLs confirms the icon and image URLs exist only when their attachment IDs do.
func TestUser_ActivityPubImageURLs(t *testing.T) {

	user := User{
		ProfileURL: "https://local.example/@alice",
		IconID:     objectID("111111111111111111111111"),
		ImageID:    objectID("222222222222222222222222"),
	}

	require.Equal(t, "https://local.example/@alice/attachments/111111111111111111111111", user.ActivityPubIconURL())
	require.Equal(t, "https://local.example/@alice/attachments/222222222222222222222222", user.ActivityPubImageURL())

	// Unlike the other endpoints, these do not check for a profile URL, so they come back root-relative
	user.ProfileURL = ""
	require.Equal(t, "/attachments/111111111111111111111111", user.ActivityPubIconURL())
	require.Equal(t, "/attachments/222222222222222222222222", user.ActivityPubImageURL())
}

// TestUser_Host confirms the host and hostname derived from the profile URL, including the odd inputs.
func TestUser_Host(t *testing.T) {

	// check defines one profile URL and the host and hostname it yields
	check := func(name string, profileURL string, wantHost string, wantHostname string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			user := User{ProfileURL: profileURL}
			require.Equal(t, wantHost, user.Host())
			require.Equal(t, wantHostname, user.Hostname())
		})
	}

	check("a public https profile", "https://local.example/@alice", "https://local.example", "local.example")
	check("a host is kept as written, with its port", "https://LOCAL.Example:443/@a", "https://LOCAL.Example:443", "local.example")
	check("credentials are dropped", "https://user:pw@local.example/@a", "https://local.example", "local.example")
	check("a bare hostname", "local.example", "https://local.example", "local.example")

	// Only Hostname drops the port and the IPv6 brackets
	check("localhost keeps its port", "http://localhost:8080/@alice", "http://localhost:8080", "localhost")
	check("an IPv6 host keeps its brackets and port", "http://[::1]:8080/@a", "http://[::1]:8080", "::1")

	// Looks wrong: with no profile URL, Host is a bare scheme, not an empty string.
	check("an empty profile URL", "", "https://", "")

	// Looks wrong: an unparseable URL yields its scheme as the hostname.
	check("a URL with a bad escape", "https://local.example/%zz", "https://https", "https")

	check("text that is not a URL is used as written", "not a url", "https://not a url", "not a url")
	check("a mailto address yields its domain", "mailto:a@b.c", "https://b.c", "b.c")
}

// FuzzUser_Host confirms any profile URL yields a host and endpoints without panic.
func FuzzUser_Host(f *testing.F) {

	f.Add("https://local.example/@alice")
	f.Add("http://localhost:8080/@alice")
	f.Add("")
	f.Add("not a url")
	f.Add("mailto:a@b.c")
	f.Add("http://[::1]:8080/@a")
	f.Add("https://local.example/%zz")
	f.Add("\xff\x00://\xfe")

	f.Fuzz(func(t *testing.T, profileURL string) {

		user := User{ProfileURL: profileURL, Username: "alice"}
		host := user.Host()
		hostname := user.Hostname()

		// Host is the profile's own scheme and host, or else a guessed scheme followed by the hostname
		if profile, err := url.Parse(profileURL); err == nil && profile.Scheme != "" && profile.Host != "" {
			if host != profile.Scheme+"://"+profile.Host {
				t.Fatalf("Host(%q) = %q, which is not the origin of the profile", profileURL, host)
			}
		} else if (host != "http://"+hostname) && (host != "https://"+hostname) {
			t.Fatalf("Host(%q) = %q, which is not a scheme plus hostname %q", profileURL, host, hostname)
		}

		// The documents built from the profile URL must not panic either
		_ = user.GetJSONLD()
		_ = user.ActivityIntentProfile()
		_ = user.MigrationJSONLD()
		_ = user.SummaryHTML()

		if (profileURL == "") != (user.ActivityPubSSEEndpoint_Inbox() == "") {
			t.Fatalf("for %q, the SSE endpoint is %q", profileURL, user.ActivityPubSSEEndpoint_Inbox())
		}
	})
}

// TestUser_ActivityIntentProfile confirms the profile handed to Activity Intents, with a full @user@host handle.
func TestUser_ActivityIntentProfile(t *testing.T) {

	user := User{
		ProfileURL:  "https://local.example/@alice",
		DisplayName: "Alice",
		Username:    "alice",
		IconID:      objectID("111111111111111111111111"),
	}

	require.Equal(t, mapof.Any{
		vocab.PropertyID:                "https://local.example/@alice",
		vocab.PropertyName:              "Alice",
		vocab.PropertyIcon:              "https://local.example/@alice/attachments/111111111111111111111111",
		vocab.PropertyURL:               "https://local.example/@alice",
		vocab.PropertyPreferredUsername: "@alice@local.example",
	}, user.ActivityIntentProfile())

	// The zero value still yields all five keys, with a handle of bare separators
	require.Equal(t, mapof.Any{
		vocab.PropertyID:                "",
		vocab.PropertyName:              "",
		vocab.PropertyIcon:              "",
		vocab.PropertyURL:               "",
		vocab.PropertyPreferredUsername: "@@",
	}, User{}.ActivityIntentProfile())
}

// TestUser_GetRank confirms the rank is the create date, in milliseconds.
func TestUser_GetRank(t *testing.T) {
	user := User{}
	user.CreateDate = 1_700_000_000_123
	require.Equal(t, int64(1_700_000_000_123), user.GetRank())
	require.Zero(t, User{}.GetRank())
}

// TestUser_Toot confirms every account field, with default images standing in for a missing icon and banner.
func TestUser_Toot(t *testing.T) {

	user := User{
		UserID:         objectID("0123456789abcdef01234567"),
		Username:       "alice",
		DisplayName:    "Alice",
		StatusMessage:  "Hello **world**",
		ProfileURL:     "https://local.example/@alice",
		IconID:         objectID("111111111111111111111111"),
		ImageID:        objectID("222222222222222222222222"),
		IsPublic:       true,
		FollowerCount:  12,
		FollowingCount: 34,
		Links:          sliceof.Object[PersonLink]{{Name: "Site", ProfileURL: "https://alice.example"}},
	}
	user.CreateDate = 1_700_000_000_123

	account := user.Toot("https://local.example")

	require.Equal(t, "0123456789abcdef01234567", account.ID)
	require.Equal(t, "alice", account.Username)
	require.Equal(t, "alice", account.Acct)
	require.Equal(t, "https://local.example/@alice", account.URL)
	require.Equal(t, "Alice", account.DisplayName)
	require.Equal(t, "Hello **world**", account.Note, "the note is the raw status message, not rendered HTML")
	require.Equal(t, "https://local.example/@alice/attachments/111111111111111111111111", account.Avatar)
	require.Equal(t, "https://local.example/@alice/attachments/111111111111111111111111", account.AvatarStatic)
	require.Equal(t, "https://local.example/@alice/attachments/222222222222222222222222", account.Header)
	require.Equal(t, "https://local.example/@alice/attachments/222222222222222222222222", account.HeaderStatic)
	require.True(t, account.Discoverable)
	require.Equal(t, "2023-11-14T22:13:20.123Z", account.CreatedAt)
	require.Equal(t, 12, account.FollowersCount)
	require.Equal(t, 34, account.FollowingCount)
	require.Len(t, account.Fields, 1)
	require.Equal(t, "Site", account.Fields[0].Name)

	// With no images, the local defaults are used
	zero := User{}.Toot("https://local.example")
	require.Equal(t, "000000000000000000000000", zero.ID)
	require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, zero.Avatar)
	require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, zero.AvatarStatic)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, zero.Header)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, zero.HeaderStatic)
	require.False(t, zero.Discoverable)
	require.Equal(t, "1970-01-01T00:00:00.000Z", zero.CreatedAt)
	require.NotNil(t, zero.Fields)
	require.Empty(t, zero.Fields)
}

// TestUser_TootFields confirms links become HTML anchors, escaped, and incomplete links are left out.
func TestUser_TootFields(t *testing.T) {

	user := User{Links: sliceof.Object[PersonLink]{
		{Name: "Site", ProfileURL: "https://alice.example"},
		{Name: "", ProfileURL: "https://no-name.example"},
		{Name: "No URL", ProfileURL: ""},
		{Name: "Hostile", ProfileURL: `https://alice.example/"><script>alert('x')</script>&x=1`},
		{Name: "<b>Bold</b>", ProfileURL: "https://bold.example"},
	}}

	require.Equal(t, []object.AccountField{
		{Name: "Site", Value: `<a href="https://alice.example" rel="me nofollow noopener" translate="no">https://alice.example</a>`},
		{
			Name:  "Hostile",
			Value: `<a href="https://alice.example/&#34;&gt;&lt;script&gt;alert(&#39;x&#39;)&lt;/script&gt;&amp;x=1" rel="me nofollow noopener" translate="no">https://alice.example/&#34;&gt;&lt;script&gt;alert(&#39;x&#39;)&lt;/script&gt;&amp;x=1</a>`,
		},

		// The name is passed through as written; only the address is escaped
		{Name: "<b>Bold</b>", Value: `<a href="https://bold.example" rel="me nofollow noopener" translate="no">https://bold.example</a>`},
	}, []object.AccountField(user.tootFields()))

	// The source form is the plain address, with the same links left out
	require.Equal(t, []object.AccountField{
		{Name: "Site", Value: "https://alice.example"},
		{Name: "Hostile", Value: `https://alice.example/"><script>alert('x')</script>&x=1`},
		{Name: "<b>Bold</b>", Value: "https://bold.example"},
	}, []object.AccountField(user.TootSourceFields()))

	// No links yields an empty, non-nil list
	require.NotNil(t, User{}.tootFields())
	require.Empty(t, User{}.tootFields())
	require.NotNil(t, User{}.TootSourceFields())
	require.Empty(t, User{}.TootSourceFields())
}

// FuzzUser_TootFields confirms no link address can break out of the anchor markup.
func FuzzUser_TootFields(f *testing.F) {

	f.Add("Site", "https://alice.example")
	f.Add("", "https://no-name.example")
	f.Add("No URL", "")
	f.Add("Hostile", `https://alice.example/"><script>alert('x')</script>`)
	f.Add("\xff", "\xfe<>\"'&")

	f.Fuzz(func(t *testing.T, name string, profileURL string) {

		user := User{Links: sliceof.Object[PersonLink]{{Name: name, ProfileURL: profileURL}}}
		fields := user.tootFields()
		sourceFields := user.TootSourceFields()

		// Both forms keep or drop the same links
		wantCount := 1

		if (name == "") || (profileURL == "") {
			wantCount = 0
		}

		if (len(fields) != wantCount) || (len(sourceFields) != wantCount) {
			t.Fatalf("for name %q and URL %q, got %d fields and %d source fields", name, profileURL, len(fields), len(sourceFields))
		}

		if wantCount == 0 {
			return
		}

		// Exactly the markup's own tags and quotes remain: two tags, six attribute quotes
		value := fields[0].Value

		if strings.Count(value, "<") != 2 || strings.Count(value, ">") != 2 || strings.Count(value, `"`) != 6 {
			t.Fatalf("the address %q escaped its anchor: %q", profileURL, value)
		}

		if sourceFields[0].Value != profileURL {
			t.Fatalf("the source field %q is not the address %q", sourceFields[0].Value, profileURL)
		}
	})
}

// TestUser_SummaryHTML_TagURLForms confirms the status message is rendered from Markdown and its hashtags are linked.
func TestUser_SummaryHTML_TagURLForms(t *testing.T) {

	user := User{
		ProfileURL:    "https://local.example/@alice",
		StatusMessage: "Hello **world** #golang",
		Hashtags:      sliceof.String{"golang"},
	}

	// With no tag URL, hashtags stay as plain text
	require.Equal(t, "<p>Hello <strong>world</strong> #golang</p>\n", user.SummaryHTML())

	// A root-relative tag URL is joined to the User's own host
	user.TagURL = "/search?q="
	require.Equal(t,
		"<p>Hello <strong>world</strong> <a href=\"https://local.example/search?q=%23golang\" target=\"_blank\" rel=\"noopener noreferrer\">#golang</a></p>\n",
		user.SummaryHTML())

	// An absolute tag URL is used as written
	user.TagURL = "https://tags.example/t/"
	require.Equal(t,
		"<p>Hello <strong>world</strong> <a href=\"https://tags.example/t/%23golang\" target=\"_blank\" rel=\"noopener noreferrer\">#golang</a></p>\n",
		user.SummaryHTML())

	// A hashtag in the text that is not in the User's list is not linked
	user.Hashtags = sliceof.String{"rust"}
	require.Equal(t, "<p>Hello <strong>world</strong> #golang</p>\n", user.SummaryHTML())

	// An empty status message renders as nothing
	require.Empty(t, User{}.SummaryHTML())
}

// TestUser_MigrationJSONLD_EveryCollection confirms the four standard collections and every Emissary collection hang off /export.
func TestUser_MigrationJSONLD_EveryCollection(t *testing.T) {

	user := User{ProfileURL: "https://local.example/@alice"}
	result := user.MigrationJSONLD()

	require.Equal(t, "https://local.example/@alice/export/outbox", result["outbox"])
	require.Equal(t, "https://local.example/@alice/export/content", result["content"])
	require.Equal(t, "https://local.example/@alice/export/following", result["following"])
	require.Equal(t, "https://local.example/@alice/export/blocked", result["blocked"])

	for _, collection := range MigrationCollections() {
		require.Equal(t, "https://local.example/@alice/export/"+collection.Path, result[collection.Key], collection.Key)
	}

	require.Len(t, result, 4+len(MigrationCollections()))

	// Spot-check one whose path differs from its key
	require.Equal(t, "https://local.example/@alice/export/emissary-newsFeed", result["emissary:newsItem"])

	// With no profile URL, the paths are root-relative
	require.Equal(t, "/export/outbox", User{}.MigrationJSONLD()["outbox"])
}

// TestUser_GetJSONLD_Complete confirms the whole actor document for a User with every optional part.
func TestUser_GetJSONLD_Complete(t *testing.T) {

	user := User{
		UserID:        objectID("0123456789abcdef01234567"),
		ProfileURL:    "https://local.example/@alice",
		Username:      "alice",
		DisplayName:   "Alice",
		StatusMessage: "Hello **world**",
		Hashtags:      sliceof.String{"golang", "two words"},
		TagURL:        "/search?q=",
		IconID:        objectID("111111111111111111111111"),
		ImageID:       objectID("222222222222222222222222"),
		IsIndexable:   delta.NewBool(true),
		Links:         sliceof.Object[PersonLink]{{Name: "Site", ProfileURL: "https://alice.example"}},
	}

	require.Equal(t, mapof.Any{
		vocab.AtContext:                 sliceof.Any{vocab.ContextTypeActivityStreams, vocab.ContextTypeSecurity, vocab.ContextTypeToot},
		vocab.PropertyID:                "https://local.example/@alice",
		vocab.PropertyType:              vocab.ActorTypePerson,
		vocab.PropertyURL:               "https://local.example/@alice",
		vocab.PropertyName:              "Alice",
		vocab.PropertyPreferredUsername: "alice",
		vocab.PropertyTootDiscoverable:  true,
		vocab.PropertyTootIndexable:     true,
		vocab.PropertyInbox:             "https://local.example/@alice/pub/inbox",
		vocab.PropertyOutbox:            "https://local.example/@alice/pub/outbox",
		vocab.PropertyFollowing:         "https://local.example/@alice/pub/following",
		vocab.PropertyFollowers:         "https://local.example/@alice/pub/followers",
		"emissary:messages":             "https://local.example/@alice/pub/inbox/direct-messages",
		vocab.PropertyEndpoints: mapof.String{
			vocab.EndpointOAuthAuthorization: "https://local.example/oauth/authorize",
			vocab.EndpointOAuthToken:         "https://local.example/oauth/token",
			vocab.EndpointStartMigration:     "https://local.example/@0123456789abcdef01234567/export/start",
			vocab.EndpointFinishMigration:    "https://local.example/@me/settings/export",
			vocab.EndpointProxyURL:           "https://local.example/.proxy",
		},
		vocab.PropertySummary: "<p>Hello <strong>world</strong></p>\n",
		vocab.PropertyIcon: mapof.Any{
			vocab.PropertyType:      vocab.ObjectTypeImage,
			vocab.PropertyMediaType: "image/webp",
			vocab.PropertyURL:       "https://local.example/@alice/attachments/111111111111111111111111",
		},
		vocab.PropertyImage: mapof.Any{
			vocab.PropertyType:      vocab.ObjectTypeImage,
			vocab.PropertyMediaType: "image/webp",
			vocab.PropertyURL:       "https://local.example/@alice/attachments/222222222222222222222222",
		},
		vocab.PropertyTag: []mapof.Any{
			{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#golang", vocab.PropertyHref: "https://local.example/search?q=%23golang"},
			{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#two words", vocab.PropertyHref: "https://local.example/search?q=%23two+words"},
		},
		vocab.PropertyAttachment: []mapof.Any{
			{
				vocab.PropertyType: "PropertyValue",
				vocab.PropertyName: "Site",
				"value":            `<a href="https://alice.example" rel="me nofollow noopener" translate="no">https://alice.example</a>`,
			},
		},
	}, user.GetJSONLD())
}

// TestUser_GetJSONLD_OptionalParts confirms each optional property is absent until its source field is set.
func TestUser_GetJSONLD_OptionalParts(t *testing.T) {

	user := User{ProfileURL: "https://local.example/@alice", Username: "alice"}
	result := user.GetJSONLD()

	for _, property := range []string{vocab.PropertySummary, vocab.PropertyIcon, vocab.PropertyImage, vocab.PropertyTag, vocab.PropertyAttachment} {
		require.NotContains(t, result, property)
	}

	require.Equal(t, false, result[vocab.PropertyTootIndexable])
	require.Equal(t, true, result[vocab.PropertyTootDiscoverable], "discoverable is always true, whatever IsPublic says")

	// Without a tag URL, hashtags are listed with no href
	user.Hashtags = sliceof.String{"golang"}
	require.Equal(t,
		[]mapof.Any{{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#golang"}},
		user.GetJSONLD()[vocab.PropertyTag])

	// An absolute tag URL is used as written
	user.TagURL = "https://tags.example/t/"
	require.Equal(t,
		[]mapof.Any{{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#golang", vocab.PropertyHref: "https://tags.example/t/%23golang"}},
		user.GetJSONLD()[vocab.PropertyTag])
}

// TestUser_GetJSONLD_ZeroValue confirms the document for an empty User, including its hostless endpoints.
func TestUser_GetJSONLD_ZeroValue(t *testing.T) {

	result := User{}.GetJSONLD()

	require.Equal(t, "", result[vocab.PropertyID])
	require.Equal(t, "", result[vocab.PropertyInbox])
	require.Equal(t, "", result[vocab.PropertyOutbox])
	require.Equal(t, "", result["emissary:messages"])

	// Looks wrong: Host() of an empty profile URL is "https://", so the "url" property is not empty.
	require.Equal(t, "https:///@", result[vocab.PropertyURL])

	require.Equal(t, mapof.String{
		vocab.EndpointOAuthAuthorization: "/oauth/authorize",
		vocab.EndpointOAuthToken:         "/oauth/token",
		vocab.EndpointStartMigration:     "/@000000000000000000000000/export/start",
		vocab.EndpointFinishMigration:    "/@me/settings/export",
		vocab.EndpointProxyURL:           "/.proxy",
	}, result[vocab.PropertyEndpoints])
}

// TestUser_GetJSONLD_KeepsPort confirms that every address keeps the port of the profile URL.
func TestUser_GetJSONLD_KeepsPort(t *testing.T) {

	user := User{ProfileURL: "http://localhost:8080/@alice", Username: "alice"}
	result := user.GetJSONLD()

	require.Equal(t, "http://localhost:8080/@alice", result[vocab.PropertyURL])
	require.Equal(t, "http://localhost:8080/@alice", result[vocab.PropertyID])
	require.Equal(t, "http://localhost:8080/oauth/token", result[vocab.PropertyEndpoints].(mapof.String)[vocab.EndpointOAuthToken])
}

// TestUser_GetJSONLD_AttachmentIsEscaped confirms that link addresses are escaped in the actor document.
func TestUser_GetJSONLD_AttachmentIsEscaped(t *testing.T) {

	user := User{
		ProfileURL: "https://local.example/@alice",
		Links: sliceof.Object[PersonLink]{
			{Name: "Hostile", ProfileURL: `https://alice.example/"><script>alert(1)</script>`},
			{Name: "", ProfileURL: ""},
		},
	}

	attachments, isSlice := user.GetJSONLD()[vocab.PropertyAttachment].([]mapof.Any)
	require.True(t, isSlice)

	// Unlike tootFields, a link with no name and no address is still published
	require.Len(t, attachments, 2)

	require.Equal(t,
		`<a href="https://alice.example/&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;" rel="me nofollow noopener" translate="no">https://alice.example/&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;</a>`,
		attachments[0]["value"])

	require.Equal(t, `<a href="" rel="me nofollow noopener" translate="no"></a>`, attachments[1]["value"])
	require.Equal(t, "", attachments[1][vocab.PropertyName])
}

// TestUser_CalcProfileFingerprint_Stable confirms the fingerprint is a SHA-256 hex digest that repeats for equal Users.
func TestUser_CalcProfileFingerprint_Stable(t *testing.T) {

	user := User{UserID: objectID("0123456789abcdef01234567"), ProfileURL: "https://local.example/@alice", Username: "alice"}

	first, err := user.CalcProfileFingerprint()
	require.NoError(t, err)
	require.Len(t, first, 64)
	require.Regexp(t, "^[0-9a-f]{64}$", first)

	second, err := user.CalcProfileFingerprint()
	require.NoError(t, err)
	require.Equal(t, first, second)

	// The zero value and invalid UTF-8 both hash without error
	_, err = User{}.CalcProfileFingerprint()
	require.NoError(t, err)

	_, err = User{DisplayName: "\xff\xfe", StatusMessage: "\xff"}.CalcProfileFingerprint()
	require.NoError(t, err)

	// The marshalling error branch is unreachable: GetJSONLD returns only strings, bools, maps and slices.
}

// TestUser_HasVerifiedEmail pins the one rule that binds a User to a guest Identity: the proved
// address must be the current address, compared without regard to case or whitespace (BUG-006025)
func TestUser_HasVerifiedEmail(t *testing.T) {

	tests := []struct {
		name     string
		email    string
		verified string
		expected bool
	}{
		{"never verified", "alice@example.com", "", false},
		{"verified the same address", "alice@example.com", "alice@example.com", true},
		{"verified in another case", "Alice@Example.com", "alice@example.com", true},
		{"verified with whitespace", " alice@example.com ", "alice@example.com", true},
		{"address changed since", "mallory@example.com", "alice@example.com", false},
		{"no address at all", "", "", false},
		{"verified but address removed", "", "alice@example.com", false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			user := NewUser()
			user.EmailAddress = test.email
			user.VerifiedEmailAddress = test.verified
			require.Equal(t, test.expected, user.HasVerifiedEmail())
		})
	}
}

// TestUser_MarkEmailVerified pins that the proof is the normalized current address, so a later
// change of address voids it with no change detection anywhere
func TestUser_MarkEmailVerified(t *testing.T) {

	user := NewUser()
	user.EmailAddress = " Alice@Example.com "
	user.MarkEmailVerified()

	require.Equal(t, "alice@example.com", user.VerifiedEmailAddress)
	require.True(t, user.HasVerifiedEmail())

	// Changing the address voids the proof
	user.EmailAddress = "mallory@example.com"
	require.False(t, user.HasVerifiedEmail())
}

// TestUser_VerifiedEmailAddress_NoFormCanWrite pins that the proof is outside UserSchema, so no
// settings form, set-data step, or import can write it
func TestUser_VerifiedEmailAddress_NoFormCanWrite(t *testing.T) {

	s := schema.New(UserSchema())
	user := NewUser()
	user.EmailAddress = "alice@example.com"

	require.Error(t, s.Set(&user, "verifiedEmailAddress", "alice@example.com"))
	require.Equal(t, "", user.VerifiedEmailAddress)
	require.False(t, user.HasVerifiedEmail())
}
