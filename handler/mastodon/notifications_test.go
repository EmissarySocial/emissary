package mastodon

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestMastodonNotificationTypesToInternal pins how Mastodon's notification type names map onto Emissary's
func TestMastodonNotificationTypesToInternal(t *testing.T) {

	require.Equal(t, []string{model.NotificationTypeDirect, model.NotificationTypeMention, model.NotificationTypeReply}, mastodonNotificationTypesToInternal([]string{"mention"}))
	require.Equal(t, []string{model.NotificationTypeLike}, mastodonNotificationTypesToInternal([]string{"favourite"}))
	require.Equal(t, []string{model.NotificationTypeAnnounce}, mastodonNotificationTypesToInternal([]string{"reblog"}))
	require.Equal(t, []string{model.NotificationTypeQuote}, mastodonNotificationTypesToInternal([]string{"quote"}))
	require.Equal(t, []string{model.NotificationTypeFollow}, mastodonNotificationTypesToInternal([]string{"follow"}))

	// Unknown names map to nothing, and several names combine in order
	require.Empty(t, mastodonNotificationTypesToInternal([]string{"poll", "quoted_update", ""}))
	require.Equal(t, []string{model.NotificationTypeQuote, model.NotificationTypeFollow}, mastodonNotificationTypesToInternal([]string{"quote", "poll", "follow"}))
}

// TestMastodonType_RoundTrips pins that every Notification type the API reports can also be filtered by that name
func TestMastodonType_RoundTrips(t *testing.T) {

	for _, notificationType := range []string{model.NotificationTypeDirect, model.NotificationTypeMention, model.NotificationTypeReply, model.NotificationTypeQuote, model.NotificationTypeLike, model.NotificationTypeAnnounce, model.NotificationTypeFollow} {
		notification := model.NewNotification()
		notification.Type = notificationType
		require.Contains(t, mastodonNotificationTypesToInternal([]string{notification.MastodonType()}), notificationType, notificationType)
	}
}

// TestUnreadCountTypes pins the type filter for the unread count
func TestUnreadCountTypes(t *testing.T) {

	// No filter at all counts every type Mastodon can show, which leaves out DISLIKE
	all := unreadCountTypes(nil, nil)
	require.Len(t, all, 7)
	require.NotContains(t, all, model.NotificationTypeDislike)

	// types[] narrows to exactly those types
	require.Equal(t, []string{model.NotificationTypeQuote}, unreadCountTypes([]string{"quote"}, []string{"quote"}))

	// exclude_types[] removes from every producible type, quotes included
	require.Equal(t,
		[]string{model.NotificationTypeDirect, model.NotificationTypeMention, model.NotificationTypeReply, model.NotificationTypeLike, model.NotificationTypeAnnounce, model.NotificationTypeFollow},
		unreadCountTypes(nil, []string{"quote"}),
	)

	require.Contains(t, unreadCountTypes(nil, []string{"follow"}), model.NotificationTypeQuote)

	// Only types Emissary never produces, or excluding every type, match nothing at all
	require.Empty(t, unreadCountTypes([]string{"admin.sign_up"}, nil))
	require.Empty(t, unreadCountTypes(nil, []string{"mention", "favourite", "reblog", "quote", "follow"}))
}

// TestNotificationCarriesStatus confirms follows never carry a status while post notifications do.
func TestNotificationCarriesStatus(t *testing.T) {

	follow := model.NewNotification()
	follow.Type = model.NotificationTypeFollow
	require.False(t, notificationCarriesStatus(follow), "a follow is about a person, not a post")

	for _, kind := range []string{model.NotificationTypeMention, model.NotificationTypeReply, model.NotificationTypeDirect, model.NotificationTypeLike, model.NotificationTypeAnnounce} {
		notification := model.NewNotification()
		notification.Type = kind
		require.True(t, notificationCarriesStatus(notification), kind)
	}
}

// TestNotificationNeedsStatus pins the types that are dropped from a list when their post cannot be read
func TestNotificationNeedsStatus(t *testing.T) {

	for _, needsStatus := range []string{"mention", "favourite", "reblog", "status", "update", "poll"} {
		require.True(t, notificationNeedsStatus(needsStatus), needsStatus)
	}

	for _, standsAlone := range []string{"follow", "follow_request", "quote", "admin.sign_up", "", "MENTION", "Mention", " mention"} {
		require.False(t, notificationNeedsStatus(standsAlone), "%q", standsAlone)
	}
}

// TestWithNotificationTypeFilters confirms each filter is added only when it names something
func TestWithNotificationTypeFilters(t *testing.T) {

	base := exp.Equal("userId", "x")

	t.Run("no filters leave the query alone", func(t *testing.T) {
		require.Equal(t, base, withNotificationTypeFilters(base, nil, nil))
		require.Equal(t, base, withNotificationTypeFilters(base, []string{}, []string{}))
	})

	t.Run("types keeps only those types", func(t *testing.T) {
		want := base.AndIn("type", []string{model.NotificationTypeLike, model.NotificationTypeFollow})
		require.Equal(t, want, withNotificationTypeFilters(base, []string{"favourite", "follow"}, nil))
	})

	t.Run("exclude_types leaves those types out", func(t *testing.T) {
		want := base.AndNotIn("type", []string{model.NotificationTypeAnnounce})
		require.Equal(t, want, withNotificationTypeFilters(base, nil, []string{"reblog"}))
	})

	t.Run("both filters apply together", func(t *testing.T) {
		want := base.
			AndIn("type", []string{model.NotificationTypeDirect, model.NotificationTypeMention, model.NotificationTypeReply}).
			AndNotIn("type", []string{model.NotificationTypeQuote})
		require.Equal(t, want, withNotificationTypeFilters(base, []string{"mention"}, []string{"quote"}))
	})

	t.Run("types that Emissary never produces match nothing", func(t *testing.T) {
		want := base.AndIn("type", []string{}).AndNotIn("type", []string{})
		require.Equal(t, want, withNotificationTypeFilters(base, []string{"poll", "status"}, []string{"admin.report"}))
	})
}

// TestGetNotificationPolicy confirms every caller is told that everything is accepted
func TestGetNotificationPolicy(t *testing.T) {

	// The handler never reads its factory, so none is needed
	policy, err := GetNotificationPolicy(nil)(model.Authorization{}, txn.GetNotificationPolicy{Host: m0UnknownHost})
	require.NoError(t, err)

	require.Equal(t, object.NotificationPolicy{
		ForNotFollowing:    "accept",
		ForNotFollowers:    "accept",
		ForNewAccounts:     "accept",
		ForPrivateMentions: "accept",
		ForLimitedAccounts: "accept",
		ForBots:            "accept",
		Summary:            object.NotificationPolicySummary{},
	}, policy)
}

// FuzzNotificationTypes asserts no type name can panic, and each maps to Emissary's own types only
func FuzzNotificationTypes(f *testing.F) {

	f.Add("mention", "follow")
	f.Add("", "MENTION")
	f.Add("favourite", "favourite")
	f.Add("\xff", "admin.sign_up")

	known := []string{
		model.NotificationTypeDirect, model.NotificationTypeMention, model.NotificationTypeReply, model.NotificationTypeLike,
		model.NotificationTypeAnnounce, model.NotificationTypeQuote, model.NotificationTypeFollow,
	}

	f.Fuzz(func(t *testing.T, first string, second string) {

		for _, internal := range mastodonNotificationTypesToInternal([]string{first, second}) {
			require.Contains(t, known, internal)
		}

		// A type filter never lets DISLIKE through, and an exclusion never adds a type
		require.NotContains(t, unreadCountTypes([]string{first}, []string{second}), model.NotificationTypeDislike)
		require.Subset(t, known, unreadCountTypes(nil, []string{first, second}))
		require.Equal(t, notificationNeedsStatus(first), slices.Contains([]string{"mention", "favourite", "reblog", "status", "update", "poll"}, first))
	})
}

// m0Notification inserts one Notification, a few milliseconds after the last
func (site *m0Site) m0Notification(t *testing.T, userID primitive.ObjectID, notificationType string, change func(*model.Notification)) model.Notification {

	t.Helper()

	time.Sleep(3 * time.Millisecond)

	notification := model.NewNotification()
	notification.UserID = userID
	notification.Type = notificationType
	notification.ActivityID = "https://other.test/activities/" + notification.NotificationID.Hex()
	notification.Actor = model.PersonLink{Name: "Ada", Username: "ada", ProfileURL: "https://other.test/users/ada"}

	if change != nil {
		change(&notification)
	}

	site.insert(t, "Notification", &notification)
	return notification
}

// m0NotificationIDs returns the ID of each notification, in order
func m0NotificationIDs(notifications []object.Notification) []string {

	ids := make([]string, len(notifications))

	for index, notification := range notifications {
		ids[index] = notification.ID
	}

	return ids
}

// TestNotifications runs every notification handler against one site
func TestNotifications(t *testing.T) {

	site := m0NewSite(t)
	broken := m0BrokenSite(t)

	alice, aliceAuth := site.user(t, "alice")
	_, bobAuth := site.user(t, "bob")

	// Alice has one post, and a note from another server is in the cache
	post := site.post(t, aliceAuth, "a post that gets reactions")
	postID, err := primitive.ObjectIDFromHex(post.ID)
	require.NoError(t, err)

	ada := site.actor(t, "ada")
	note := site.note(t, "mention", ada, "<p>hello alice</p>", nil)

	// Alice's notifications, oldest first
	follow := site.m0Notification(t, alice.UserID, model.NotificationTypeFollow, func(n *model.Notification) { n.ObjectURL = alice.ProfileURL })
	like := site.m0Notification(t, alice.UserID, model.NotificationTypeLike, func(n *model.Notification) { n.StreamID = postID })
	mention := site.m0Notification(t, alice.UserID, model.NotificationTypeMention, func(n *model.Notification) { n.ObjectURL = note })
	unreadable := site.m0Notification(t, alice.UserID, model.NotificationTypeMention, func(n *model.Notification) { n.ObjectURL = "not a url" })
	dislike := site.m0Notification(t, alice.UserID, model.NotificationTypeDislike, func(n *model.Notification) { n.StreamID = postID })
	boostOfGone := site.m0Notification(t, alice.UserID, model.NotificationTypeAnnounce, func(n *model.Notification) { n.StreamID = primitive.NewObjectID() })
	quote := site.m0Notification(t, alice.UserID, model.NotificationTypeQuote, nil)
	direct := site.m0Notification(t, alice.UserID, model.NotificationTypeDirect, func(n *model.Notification) {
		n.Subtype = model.NotificationSubtypePlaintext
		n.ObjectURL = note
		n.ReadDate = 1
	})

	bobs := site.m0Notification(t, bobAuth.UserID, model.NotificationTypeQuote, nil)

	// date returns one notification's create date, as a cursor
	date := func(notification model.Notification) string {
		return strconv.FormatInt(notification.CreateDate, 10)
	}

	t.Run("GetNotifications", func(t *testing.T) {

		handler := GetNotifications(site.server)

		t.Run("a host this server does not serve", func(t *testing.T) {
			notifications, pageInfo, err := handler(aliceAuth, txn.GetNotifications{Host: m0UnknownHost})
			m0RequireMisdirected(t, err)
			require.Equal(t, []object.Notification{}, notifications, "an empty array even with an error")
			require.Equal(t, toot.PageInfo{}, pageInfo)
		})

		t.Run("a failing database", func(t *testing.T) {
			notifications, _, err := GetNotifications(broken.server)(aliceAuth, txn.GetNotifications{Host: broken.host})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
			require.Equal(t, "Querying notifications", derp.Message(err))
			require.Equal(t, []object.Notification{}, notifications)
		})

		// check asks for one page of Alice's notifications, and confirms which come back
		check := func(name string, transaction txn.GetNotifications, wantPage toot.PageInfo, want ...model.Notification) {
			t.Helper()
			t.Run(name, func(t *testing.T) {
				transaction.Host = site.host
				notifications, pageInfo, err := handler(aliceAuth, transaction)
				require.NoError(t, err)

				wantIDs := make([]string, len(want))
				for index, notification := range want {
					wantIDs[index] = notification.NotificationID.Hex()
				}

				require.Equal(t, wantIDs, m0NotificationIDs(notifications))
				require.Equal(t, wantPage, pageInfo)
			})
		}

		// The cursors span every notification the query found, including the ones dropped for want of a post
		whole := toot.PageInfo{MinID: date(direct), MaxID: date(follow)}

		check("newest first, without dislikes or posts that cannot be read", txn.GetNotifications{}, whole, direct, quote, mention, like, follow)
		check("a limit counts the dropped ones too", txn.GetNotifications{Limit: 3}, toot.PageInfo{MinID: date(direct), MaxID: date(boostOfGone)}, direct, quote)
		check("only mentions", txn.GetNotifications{Types: []string{"mention"}}, toot.PageInfo{MinID: date(direct), MaxID: date(mention)}, direct, mention)
		check("everything but mentions and follows", txn.GetNotifications{ExcludeTypes: []string{"mention", "follow"}}, toot.PageInfo{MinID: date(quote), MaxID: date(like)}, quote, like)
		check("a type Emissary never produces matches nothing", txn.GetNotifications{Types: []string{"poll"}}, toot.PageInfo{})
		check("older than a date", txn.GetNotifications{MaxID: date(mention)}, toot.PageInfo{MinID: date(like), MaxID: date(follow)}, like, follow)
		check("older than a notification, named by its ID", txn.GetNotifications{MaxID: mention.NotificationID.Hex()}, toot.PageInfo{MinID: date(like), MaxID: date(follow)}, like, follow)
		check("newer than a notification, named by its ID", txn.GetNotifications{MinID: quote.NotificationID.Hex()}, toot.PageInfo{MinID: date(direct), MaxID: date(direct)}, direct)
		check("since a notification, named by its ID", txn.GetNotifications{SinceID: boostOfGone.NotificationID.Hex()}, toot.PageInfo{MinID: date(direct), MaxID: date(quote)}, direct, quote)
		check("another User's notification is not a cursor", txn.GetNotifications{MaxID: bobs.NotificationID.Hex()}, whole, direct, quote, mention, like, follow)
		check("a cursor that is neither a date nor an ID is ignored", txn.GetNotifications{MaxID: "garbage"}, whole, direct, quote, mention, like, follow)

		t.Run("each kind of notification", func(t *testing.T) {
			notifications, _, err := handler(aliceAuth, txn.GetNotifications{Host: site.host})
			require.NoError(t, err)
			require.Len(t, notifications, 5)

			// A direct message is a mention whose status was read from the other server
			require.Equal(t, "mention", notifications[0].Type)
			require.NotNil(t, notifications[0].Status)
			require.Equal(t, note, notifications[0].Status.URI)
			require.Equal(t, "<p>hello alice</p>", notifications[0].Status.Content)
			require.Equal(t, model.EncodeRemoteStatusID(note), notifications[0].Status.ID)
			require.Equal(t, model.MastodonDate(time.UnixMilli(direct.CreateDate)), notifications[0].CreatedAt)

			// A quote stands alone
			require.Equal(t, "quote", notifications[1].Type)
			require.Nil(t, notifications[1].Status)

			// A like includes the recipient's own post
			require.Equal(t, "favourite", notifications[3].Type)
			require.NotNil(t, notifications[3].Status)
			require.Equal(t, post.ID, notifications[3].Status.ID)
			require.Equal(t, "<p>a post that gets reactions</p>", notifications[3].Status.Content)

			// A follow names a person, never a post
			require.Equal(t, "follow", notifications[4].Type)
			require.Nil(t, notifications[4].Status)
			require.Equal(t, "Ada", notifications[4].Account.DisplayName)
			require.Equal(t, model.EncodeRemoteAccountID("https://other.test/users/ada"), notifications[4].Account.ID)
		})

		t.Run("another User and an anonymous caller", func(t *testing.T) {
			notifications, _, err := handler(bobAuth, txn.GetNotifications{Host: site.host})
			require.NoError(t, err)
			require.Equal(t, []string{bobs.NotificationID.Hex()}, m0NotificationIDs(notifications))

			notifications, pageInfo, err := handler(model.Authorization{}, txn.GetNotifications{Host: site.host})
			require.NoError(t, err)
			require.Empty(t, notifications)
			require.Equal(t, toot.PageInfo{}, pageInfo)
		})
	})

	t.Run("GetNotification", func(t *testing.T) {

		handler := GetNotification(site.server)

		t.Run("a host this server does not serve is refused before the ID is read", func(t *testing.T) {
			_, err := handler(aliceAuth, txn.GetNotification{Host: m0UnknownHost, ID: "not-hex"})
			m0RequireMisdirected(t, err)
		})

		t.Run("an ID that is not an ID", func(t *testing.T) {
			for _, id := range []string{"", "not-hex", "zzzzzzzzzzzzzzzzzzzzzzzz", like.NotificationID.Hex() + "0", "b" + like.NotificationID.Hex()} {
				notification, err := handler(aliceAuth, txn.GetNotification{Host: site.host, ID: id})
				require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), "%q", id)
				require.Equal(t, object.Notification{}, notification)
			}
		})

		t.Run("a notification that does not exist, or is someone else's", func(t *testing.T) {
			_, err := handler(aliceAuth, txn.GetNotification{Host: site.host, ID: primitive.NewObjectID().Hex()})
			require.True(t, derp.IsNotFound(err))

			_, err = handler(aliceAuth, txn.GetNotification{Host: site.host, ID: bobs.NotificationID.Hex()})
			require.True(t, derp.IsNotFound(err))

			_, err = handler(model.Authorization{}, txn.GetNotification{Host: site.host, ID: like.NotificationID.Hex()})
			require.True(t, derp.IsNotFound(err))
		})

		t.Run("a failing database", func(t *testing.T) {
			_, err := GetNotification(broken.server)(aliceAuth, txn.GetNotification{Host: broken.host, ID: like.NotificationID.Hex()})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		})

		t.Run("one notification, but never one a list would drop", func(t *testing.T) {
			notification, err := handler(aliceAuth, txn.GetNotification{Host: site.host, ID: like.NotificationID.Hex()})
			require.NoError(t, err)
			require.Equal(t, "favourite", notification.Type)
			require.NotNil(t, notification.Status)
			require.Equal(t, post.ID, notification.Status.ID)

			// The post cannot be read, so the mention has no status
			notification, err = handler(aliceAuth, txn.GetNotification{Host: site.host, ID: unreadable.NotificationID.Hex()})
			require.NoError(t, err)
			require.Equal(t, "mention", notification.Type)
			require.Nil(t, notification.Status)

			// A dislike has no Mastodon type, so it is hidden here as it is from the list
			_, err = handler(aliceAuth, txn.GetNotification{Host: site.host, ID: dislike.NotificationID.Hex()})
			require.True(t, derp.IsNotFound(err))
		})
	})

	t.Run("GetNotifications_UnreadCount", func(t *testing.T) {

		handler := GetNotifications_UnreadCount(site.server)

		// count returns Alice's unread count for these filters
		count := func(types []string, excludeTypes []string) int {
			result, err := handler(aliceAuth, txn.GetNotifications_UnreadCount{Host: site.host, Types: types, ExcludeTypes: excludeTypes})
			require.NoError(t, err)
			return result.Count
		}

		require.Equal(t, 6, count(nil, nil), "every unread notification but the dislike, which no list shows")

		require.Equal(t, 2, count([]string{"mention"}, nil), "the read direct message is not counted")
		require.Equal(t, 1, count([]string{"follow"}, nil))
		require.Equal(t, 2, count([]string{"favourite", "reblog"}, nil))
		require.Equal(t, 4, count(nil, []string{"mention"}), "an exclusion leaves the dislike out, as it names every other type")
		require.Equal(t, 6, count(nil, []string{"poll"}), "excluding a type Emissary never produces still leaves the dislike out")
		require.Equal(t, 1, count([]string{"follow"}, []string{"follow"}), "types wins over exclude_types")

		require.Equal(t, 0, count([]string{"poll"}, nil), "a type Emissary never produces counts nothing")

		t.Run("another User, an anonymous caller, an unserved host and a failing database", func(t *testing.T) {
			result, err := handler(bobAuth, txn.GetNotifications_UnreadCount{Host: site.host})
			require.NoError(t, err)
			require.Equal(t, 1, result.Count)

			result, err = handler(model.Authorization{}, txn.GetNotifications_UnreadCount{Host: site.host})
			require.NoError(t, err)
			require.Equal(t, 0, result.Count)

			_, err = handler(aliceAuth, txn.GetNotifications_UnreadCount{Host: m0UnknownHost})
			m0RequireMisdirected(t, err)

			_, err = GetNotifications_UnreadCount(broken.server)(aliceAuth, txn.GetNotifications_UnreadCount{Host: broken.host})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
			require.Equal(t, "Counting unread notifications", derp.Message(err))
		})
	})

	t.Run("notificationCursor", func(t *testing.T) {
		createDate, found := notificationCursor(site.factory, site.session(t), alice.UserID)(like.NotificationID)
		require.True(t, found)
		require.Equal(t, like.CreateDate, createDate)

		_, found = notificationCursor(site.factory, site.session(t), bobAuth.UserID)(like.NotificationID)
		require.False(t, found)

		_, found = notificationCursor(site.factory, site.session(t), alice.UserID)(primitive.NilObjectID)
		require.False(t, found)
	})

	t.Run("notificationsToToots keeps order and drops nothing it should keep", func(t *testing.T) {
		require.Empty(t, notificationsToToots(site.factory, site.session(t), aliceAuth, nil))

		// More notifications than run at once
		many := make([]model.Notification, 40)
		want := make([]string, 40)
		for index := range many {
			many[index] = model.NewNotification()
			many[index].Type = model.NotificationTypeFollow
			want[index] = many[index].NotificationID.Hex()
		}

		require.Equal(t, want, m0NotificationIDs(notificationsToToots(site.factory, site.session(t), aliceAuth, many)))
	})

	t.Run("PostNotification_Dismiss", func(t *testing.T) {

		handler := PostNotification_Dismiss(site.server)

		// exists reports whether one of Alice's notifications is still there
		exists := func(notification model.Notification, userID primitive.ObjectID) bool {
			loaded := model.NewNotification()
			return site.factory.Notification().LoadByID(site.session(t), userID, notification.NotificationID, &loaded) == nil
		}

		t.Run("a host this server does not serve", func(t *testing.T) {
			_, err := handler(aliceAuth, txn.PostNotification_Dismiss{Host: m0UnknownHost, ID: quote.NotificationID.Hex()})
			m0RequireMisdirected(t, err)
		})

		t.Run("an ID that is not an ID", func(t *testing.T) {
			for _, id := range []string{"", "not-hex", quote.NotificationID.Hex() + "0"} {
				_, err := handler(aliceAuth, txn.PostNotification_Dismiss{Host: site.host, ID: id})
				require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), "%q", id)
			}
		})

		t.Run("a failing database", func(t *testing.T) {
			_, err := PostNotification_Dismiss(broken.server)(aliceAuth, txn.PostNotification_Dismiss{Host: broken.host, ID: quote.NotificationID.Hex()})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		})

		t.Run("a notification that does not exist succeeds", func(t *testing.T) {
			notification, err := handler(aliceAuth, txn.PostNotification_Dismiss{Host: site.host, ID: primitive.NewObjectID().Hex()})
			require.NoError(t, err)
			require.Equal(t, object.Notification{}, notification)
		})

		t.Run("someone else's notification succeeds and removes nothing", func(t *testing.T) {
			_, err := handler(aliceAuth, txn.PostNotification_Dismiss{Host: site.host, ID: bobs.NotificationID.Hex()})
			require.NoError(t, err)
			require.True(t, exists(bobs, bobAuth.UserID))
		})

		t.Run("the owner dismisses one, and may do so twice", func(t *testing.T) {
			require.True(t, exists(quote, alice.UserID))

			notification, err := handler(aliceAuth, txn.PostNotification_Dismiss{Host: site.host, ID: quote.NotificationID.Hex()})
			require.NoError(t, err)
			require.Equal(t, object.Notification{}, notification)
			require.False(t, exists(quote, alice.UserID))
			require.True(t, exists(like, alice.UserID), "the others stay")

			_, err = handler(aliceAuth, txn.PostNotification_Dismiss{Host: site.host, ID: quote.NotificationID.Hex()})
			require.NoError(t, err)
		})
	})

	t.Run("PostNotifications_Clear", func(t *testing.T) {

		handler := PostNotifications_Clear(site.server)

		_, err := handler(aliceAuth, txn.PostNotifications_Clear{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)

		_, err = PostNotifications_Clear(broken.server)(aliceAuth, txn.PostNotifications_Clear{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Clearing notifications", derp.Message(err))

		// An anonymous caller clears nothing
		_, err = handler(model.Authorization{}, txn.PostNotifications_Clear{Host: site.host})
		require.NoError(t, err)

		before, _, err := GetNotifications(site.server)(aliceAuth, txn.GetNotifications{Host: site.host})
		require.NoError(t, err)
		require.NotEmpty(t, before)

		// Alice clears her own
		cleared, err := handler(aliceAuth, txn.PostNotifications_Clear{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, object.Notification{}, cleared)

		after, pageInfo, err := GetNotifications(site.server)(aliceAuth, txn.GetNotifications{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, after)
		require.Equal(t, toot.PageInfo{}, pageInfo)

		unread, err := GetNotifications_UnreadCount(site.server)(aliceAuth, txn.GetNotifications_UnreadCount{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, 0, unread.Count, "the hidden dislike is cleared too")

		// Bob's are untouched
		bobsAfter, _, err := GetNotifications(site.server)(bobAuth, txn.GetNotifications{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []string{bobs.NotificationID.Hex()}, m0NotificationIDs(bobsAfter))

		// Clearing an empty list succeeds
		_, err = handler(aliceAuth, txn.PostNotifications_Clear{Host: site.host})
		require.NoError(t, err)
	})
}

// TestNotificationToToot_NamesTheRightPost confirms that a reply or a quote shows the other person's
// post, and that a reaction shows the recipient's own
func TestNotificationToToot_NamesTheRightPost(t *testing.T) {

	site := m0NewSite(t)
	alice, aliceAuth := site.user(t, "alice")
	mine := site.stream(t, site.post(t, aliceAuth, "my own post").ID)
	theirs := site.note(t, "answer", site.actor(t, "ada"), "<p>their post</p>", nil)

	// check stores one notification, as its producer does, and confirms which post its status shows
	check := func(notificationType string, objectURL string, wantType string, wantURI string, wantContent string) {
		t.Helper()

		notification := site.m0Notification(t, alice.UserID, notificationType, func(n *model.Notification) {
			n.ObjectURL = objectURL
			n.StreamID = mine.StreamID
		})

		result := notificationToToot(site.factory, site.session(t), aliceAuth, notification)
		require.Equal(t, wantType, result.Type, notificationType)
		require.NotNil(t, result.Status, notificationType)
		require.Equal(t, wantURI, result.Status.URI, notificationType)
		require.Equal(t, wantContent, result.Status.Content, notificationType)
	}

	check(model.NotificationTypeReply, theirs, "mention", theirs, "<p>their post</p>")
	check(model.NotificationTypeQuote, theirs, "quote", theirs, "<p>their post</p>")
	check(model.NotificationTypeLike, mine.URL, "favourite", mine.URL, "<p>my own post</p>")
	check(model.NotificationTypeDislike, mine.URL, "", mine.URL, "<p>my own post</p>")
	check(model.NotificationTypeAnnounce, mine.URL, "reblog", mine.URL, "<p>my own post</p>")
}
