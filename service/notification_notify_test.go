package service

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// A Create wrapper is judged by the delivering actor's identity keys AND the inner object's content
// keys -- so a TAG rule reaches the hashtags on the wrapped Note (D12/R16).
func TestNotificationMatchKeys_CreateWithTags(t *testing.T) {

	activity := streams.NewDocument(map[string]any{
		vocab.PropertyType:  vocab.ActivityTypeCreate,
		vocab.PropertyActor: "https://origin.example/@author",
		vocab.PropertyObject: map[string]any{
			vocab.PropertyID:           "https://origin.example/tagged",
			vocab.PropertyAttributedTo: "https://origin.example/@author",
			vocab.PropertyTag: map[string]any{
				vocab.PropertyType: vocab.LinkTypeHashtag,
				vocab.PropertyName: "#qatest",
			},
		},
	})

	keys := notificationMatchKeys(activity)

	require.Contains(t, keys, "ACTOR:https://origin.example/@author")
	require.Contains(t, keys, "DOMAIN:origin.example")
	require.Contains(t, keys, "TAG:qatest")
}

// A Follow whose object is a bare URL contributes actor keys only -- the string object is never
// fetched, and produces no keys of its own.
func TestNotificationMatchKeys_FollowBareObject(t *testing.T) {

	activity := streams.NewDocument(map[string]any{
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  "https://origin.example/@follower",
		vocab.PropertyObject: "https://local.example/@me",
	})

	keys := notificationMatchKeys(activity)

	require.Contains(t, keys, "ACTOR:https://origin.example/@follower")
	require.NotContains(t, keys, "ACTOR:https://local.example/@me")

	for _, key := range keys {
		require.False(t, strings.HasPrefix(key, "TAG:"), key)
	}
}

// TestReactionType verifies that each reaction activity maps to its Notification type, and that unknown types fall back to "Like"
func TestReactionType(t *testing.T) {
	require.Equal(t, model.NotificationTypeLike, reactionType(vocab.ActivityTypeLike))
	require.Equal(t, model.NotificationTypeDislike, reactionType(vocab.ActivityTypeDislike))
	require.Equal(t, model.NotificationTypeAnnounce, reactionType(vocab.ActivityTypeAnnounce))
	require.Equal(t, model.NotificationTypeLike, reactionType("SomethingElse")) // default
}

// TestPlainText_StripsTags verifies that HTML markup is removed from a notification summary
func TestPlainText_StripsTags(t *testing.T) {
	result := plainText("<p>Hello <b>world</b></p>")
	require.Equal(t, "Hello world", result)
}

// TestPlainText_UnescapesEntities verifies that HTML entities are decoded in a notification summary
func TestPlainText_UnescapesEntities(t *testing.T) {
	result := plainText("Fish &amp; chips")
	require.Equal(t, "Fish & chips", result)
}

// TestPlainText_Truncates verifies that an over-long summary is cut to the maximum length, plus an ellipsis
func TestPlainText_Truncates(t *testing.T) {
	long := strings.Repeat("a", objectSummaryMaxLength+50)
	result := plainText(long)

	// Truncated to the max length plus a single ellipsis rune
	require.Equal(t, objectSummaryMaxLength+1, len([]rune(result)))
	require.True(t, strings.HasSuffix(result, "…"))
}

// TestPlainText_ShortStringUnchanged verifies that a short summary passes through untouched
func TestPlainText_ShortStringUnchanged(t *testing.T) {
	require.Equal(t, "short", plainText("short"))
	require.Equal(t, "", plainText(""))
}

/******************************************
 * Against a real MongoDB
 ******************************************/

// svcaNotifyTest contains a Notification service on example.com, its session, and the User being notified
type svcaNotifyTest struct {
	service *Notification
	session svcaSession
	user    model.User
}

// svcaActorURL is the remote actor that sends every activity in these tests
const svcaActorURL = "https://remote.example/@bob"

// newSvcaNotifyTest returns a Notification service wired with every service that notify calls
func newSvcaNotifyTest(t *testing.T) svcaNotifyTest {

	t.Helper()

	const host = "https://example.com"

	user := model.NewUser()
	user.ProfileURL = host + "/@" + user.UserID.Hex()

	service := &Notification{
		followingService: &Following{},
		ruleService:      &Rule{},
		streamService:    &Stream{locatorService: &Locator{host: host}, host: host},
		host:             host + ":8443",
	}

	return svcaNotifyTest{service: service, session: svcaMongo(t), user: user}
}

// actor returns the sending actor as an embedded object, so that nothing is fetched
func (test svcaNotifyTest) actor() mapof.Any {
	return mapof.Any{
		vocab.PropertyID:                svcaActorURL,
		vocab.PropertyType:              vocab.ActorTypePerson,
		vocab.PropertyName:              "Bob",
		vocab.PropertyPreferredUsername: "bob",
		vocab.PropertyInbox:             svcaActorURL + "/inbox",
		vocab.PropertyIcon:              mapof.Any{vocab.PropertyType: vocab.ObjectTypeImage, vocab.PropertyURL: "https://remote.example/bob.png"},
	}
}

// activity returns an activity from the sending actor, with the given type, id, and extra properties
func (test svcaNotifyTest) activity(activityType string, activityID string, extra mapof.Any) streams.Document {

	value := mapof.Any{
		vocab.PropertyType:  activityType,
		vocab.PropertyActor: test.actor(),
	}

	if activityID != "" {
		value[vocab.PropertyID] = activityID
	}

	for key, item := range extra {
		value[key] = item
	}

	return svcaDocument(value)
}

// public is the addressing of a public activity
func (test svcaNotifyTest) public() []any {
	return []any{vocab.NamespaceActivityStreamsPublic}
}

// mention returns a tag list that mentions the given actor
func (test svcaNotifyTest) mention(href string) []any {
	return []any{mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: href}}
}

// saveStream stores a public Stream that the given User wrote, and returns it
func (test svcaNotifyTest) saveStream(t *testing.T, ownerID primitive.ObjectID, mutate func(*model.Stream)) model.Stream {

	t.Helper()

	stream := model.NewStream()
	stream.URL = "https://example.com/" + stream.StreamID.Hex()
	stream.Label = "My <b>first</b> post"
	stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous}
	stream.AttributedTo = model.PersonLink{UserID: ownerID}

	if mutate != nil {
		mutate(&stream)
	}

	require.NoError(t, test.session.Collection("Stream").Save(&stream, "test setup"))
	return stream
}

// saveRule stores a Rule of this test's User against the sending actor
func (test svcaNotifyTest) saveRule(t *testing.T, action string) {

	t.Helper()

	rule := model.NewRule()
	rule.UserID = test.user.UserID
	rule.Type = model.RuleTypeActor
	rule.Action = action
	rule.Trigger = svcaActorURL
	rule.MatchKey = model.RuleMatchKey(model.RuleTypeActor, svcaActorURL)
	require.NoError(t, test.session.Collection("Rule").Save(&rule, "test setup"))
}

// all returns every Notification stored for this test's User
func (test svcaNotifyTest) all(t *testing.T) []model.Notification {

	t.Helper()

	result, err := test.service.QueryByUserID(test.session, test.user.UserID, exp.All())
	require.NoError(t, err)
	return result
}

// only returns the single Notification stored for this test's User
func (test svcaNotifyTest) only(t *testing.T) model.Notification {
	t.Helper()
	result := test.all(t)
	require.Len(t, result, 1)
	return result[0]
}

// TestNotifyFromActivity_Classification verifies which Notification, if any, each inbound activity creates
func TestNotifyFromActivity_Classification(t *testing.T) {

	// check defines one activity, and the type and subtype of the single Notification it creates
	check := func(name string, build func(t *testing.T, test svcaNotifyTest) streams.Document, wantType string, wantSubtype string, verify func(t *testing.T, test svcaNotifyTest, notification model.Notification)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := newSvcaNotifyTest(t)
			require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, build(t, test)))

			notification := test.only(t)
			require.Equal(t, wantType, notification.Type)
			require.Equal(t, wantSubtype, notification.Subtype)
			require.Equal(t, test.user.UserID, notification.UserID)
			require.Equal(t, svcaActorURL, notification.Actor.ProfileURL)

			if verify != nil {
				verify(t, test, notification)
			}
		})
	}

	// checkNone defines one activity that creates no Notification
	checkNone := func(name string, build func(t *testing.T, test svcaNotifyTest) streams.Document) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := newSvcaNotifyTest(t)
			require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, build(t, test)))
			require.Empty(t, test.all(t))
			require.Empty(t, test.session.taskNames())
		})
	}

	const noteURL = "https://remote.example/notes/1"
	const activityURL = "https://remote.example/activities/1"

	check("a private Create addressed to the User is DIRECT, with a plaintext codec",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyTo: []any{test.user.ProfileURL},
				vocab.PropertyObject: mapof.Any{
					vocab.PropertyID: noteURL, vocab.PropertyType: vocab.ObjectTypeNote,
					vocab.PropertyContent: "<p>psst</p>", vocab.PropertyInReplyTo: "https://remote.example/notes/0",
				},
			})
		},
		model.NotificationTypeDirect, model.NotificationSubtypePlaintext,
		func(t *testing.T, test svcaNotifyTest, notification model.Notification) {
			require.Equal(t, noteURL, notification.ObjectURL)
			require.Equal(t, "psst", notification.ObjectSummary)
			require.Equal(t, "https://remote.example/notes/0", notification.InReplyTo)
			require.Equal(t, activityURL, notification.ActivityID)
			require.True(t, notification.StreamID.IsZero())
			require.False(t, notification.IsRead())
		})

	check("an encrypted DIRECT message stores its codec, and no summary",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyObject: mapof.Any{
					vocab.PropertyID: noteURL, vocab.PropertyType: vocab.ObjectTypeNote,
					vocab.PropertyTo:      []any{test.user.ProfileURL},
					vocab.PropertyContent: "b3BhcXVlIGNpcGhlcnRleHQ", vocab.PropertyMediaType: vocab.MediaTypeMLS,
				},
			})
		},
		model.NotificationTypeDirect, model.NotificationSubtypeMLS,
		func(t *testing.T, test svcaNotifyTest, notification model.Notification) {
			require.Empty(t, notification.ObjectSummary)
			require.Equal(t, noteURL, notification.ObjectURL)
		})

	check("a private message that replies to the User's own post is still DIRECT",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			stream := test.saveStream(t, test.user.UserID, nil)
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyTo:     []any{test.user.ProfileURL},
				vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyName: "A name", vocab.PropertyContent: "ignored", vocab.PropertyInReplyTo: stream.URL},
			})
		},
		model.NotificationTypeDirect, model.NotificationSubtypePlaintext,
		func(t *testing.T, test svcaNotifyTest, notification model.Notification) {
			require.Equal(t, "A name", notification.ObjectSummary, "the name is preferred to the content")
			require.True(t, notification.StreamID.IsZero())
		})

	check("a public Create that replies to the User's post is a REPLY",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			stream := test.saveStream(t, test.user.UserID, nil)
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyTo: test.public(),
				vocab.PropertyObject: mapof.Any{
					vocab.PropertyID: noteURL, vocab.PropertySummary: "the summary", vocab.PropertyInReplyTo: stream.URL,
					vocab.PropertyTag: test.mention(test.user.ProfileURL),
				},
			})
		},
		model.NotificationTypeReply, model.NotificationSubtypeNotFollowing,
		func(t *testing.T, test svcaNotifyTest, notification model.Notification) {
			require.Equal(t, "the summary", notification.ObjectSummary, "the summary is used when there is no name or content")
			require.False(t, notification.StreamID.IsZero())
			require.Equal(t, "https://example.com/"+notification.StreamID.Hex(), notification.InReplyTo)
		})

	check("a followers-only reply to the User's post is a REPLY, not DIRECT",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			stream := test.saveStream(t, test.user.UserID, nil)
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyTo:     []any{svcaActorURL + "/followers"},
				vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyInReplyTo: stream.URL},
			})
		},
		model.NotificationTypeReply, model.NotificationSubtypeNotFollowing, nil)

	check("a reply to a private Stream with closed replies still notifies",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			stream := test.saveStream(t, test.user.UserID, func(stream *model.Stream) {
				stream.DefaultAllow = model.Permissions{}
				stream.ReplyPolicy = model.ReplyPolicyNobody
			})
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyTo:     test.public(),
				vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyInReplyTo: stream.URL},
			})
		},
		model.NotificationTypeReply, model.NotificationSubtypeNotFollowing, nil)

	check("a public Create that mentions the User is a MENTION",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyTo: test.public(),
				vocab.PropertyObject: mapof.Any{
					vocab.PropertyID: noteURL, vocab.PropertyContent: "hi <a href='x'>@alice</a>",
					vocab.PropertyTag: []any{
						"https://remote.example/tags/bare",
						mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#tag"},
						mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: "https://remote.example/@carol"},
						mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: test.user.ProfileURL},
					},
				},
			})
		},
		model.NotificationTypeMention, model.NotificationSubtypeNotFollowing,
		func(t *testing.T, test svcaNotifyTest, notification model.Notification) {
			require.Equal(t, "hi @alice", notification.ObjectSummary)
			require.Empty(t, notification.InReplyTo)
		})

	check("a reply to another User's post that mentions this User is a MENTION",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			stream := test.saveStream(t, primitive.NewObjectID(), nil)
			return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
				vocab.PropertyTo:     test.public(),
				vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyInReplyTo: stream.URL, vocab.PropertyTag: test.mention(test.user.ProfileURL)},
			})
		},
		model.NotificationTypeMention, model.NotificationSubtypeNotFollowing,
		func(t *testing.T, test svcaNotifyTest, notification model.Notification) {
			require.True(t, notification.StreamID.IsZero())
			require.NotEmpty(t, notification.InReplyTo)
		})

	check("an Update that mentions the User, with no earlier record, is a MENTION",
		func(t *testing.T, test svcaNotifyTest) streams.Document {
			stream := test.saveStream(t, test.user.UserID, nil)
			return test.activity(vocab.ActivityTypeUpdate, activityURL, mapof.Any{
				vocab.PropertyTo:     test.public(),
				vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyInReplyTo: stream.URL, vocab.PropertyTag: test.mention(test.user.ProfileURL)},
			})
		},
		model.NotificationTypeMention, model.NotificationSubtypeNotFollowing, nil)

	for activityType, wantType := range map[string]string{
		vocab.ActivityTypeLike:     model.NotificationTypeLike,
		vocab.ActivityTypeDislike:  model.NotificationTypeDislike,
		vocab.ActivityTypeAnnounce: model.NotificationTypeAnnounce,
	} {
		check("a "+activityType+" of the User's post is a "+wantType,
			func(t *testing.T, test svcaNotifyTest) streams.Document {
				stream := test.saveStream(t, test.user.UserID, nil)
				return test.activity(activityType, activityURL, mapof.Any{vocab.PropertyObject: stream.URL})
			},
			wantType, model.NotificationSubtypeNotFollowing,
			func(t *testing.T, test svcaNotifyTest, notification model.Notification) {
				require.Equal(t, "https://example.com/"+notification.StreamID.Hex(), notification.ObjectURL)
				require.Equal(t, "My first post", notification.ObjectSummary, "the Stream's label, with its tags removed")
				require.True(t, notification.IsRead(), "a reaction is off by default, so it is stored already read")
			})
	}

	checkNone("the User's own activity", func(t *testing.T, test svcaNotifyTest) streams.Document {
		stream := test.saveStream(t, test.user.UserID, nil)
		return svcaDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeLike, vocab.PropertyActor: test.user.ProfileURL, vocab.PropertyObject: stream.URL})
	})

	checkNone("a public Create that names no one", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
			vocab.PropertyTo:     test.public(),
			vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyContent: "hello world"},
		})
	})

	checkNone("a followers-only Create that names no one", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
			vocab.PropertyTo:     []any{svcaActorURL + "/followers"},
			vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyContent: "hello followers"},
		})
	})

	checkNone("a mention with no address, or of someone else", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
			vocab.PropertyTo: test.public(),
			vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyTag: []any{
				mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyName: "@alice"},
				mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: test.user.ProfileURL + "/"},
			}},
		})
	})

	checkNone("a reply to a public Stream with closed replies", func(t *testing.T, test svcaNotifyTest) streams.Document {
		stream := test.saveStream(t, test.user.UserID, func(stream *model.Stream) { stream.ReplyPolicy = model.ReplyPolicyNobody })
		return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
			vocab.PropertyTo: test.public(),
			vocab.PropertyObject: mapof.Any{
				vocab.PropertyID: noteURL, vocab.PropertyInReplyTo: stream.URL,
				vocab.PropertyTag: test.mention(test.user.ProfileURL),
			},
		})
	})

	checkNone("a reply to another User's post that names no one", func(t *testing.T, test svcaNotifyTest) streams.Document {
		stream := test.saveStream(t, primitive.NewObjectID(), nil)
		return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
			vocab.PropertyTo:     test.public(),
			vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyInReplyTo: stream.URL},
		})
	})

	checkNone("a reply to a post on another server", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeCreate, activityURL, mapof.Any{
			vocab.PropertyTo:     test.public(),
			vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyInReplyTo: "https://elsewhere.example/notes/9"},
		})
	})

	checkNone("a Like of another User's post", func(t *testing.T, test svcaNotifyTest) streams.Document {
		stream := test.saveStream(t, primitive.NewObjectID(), nil)
		return test.activity(vocab.ActivityTypeLike, activityURL, mapof.Any{vocab.PropertyObject: stream.URL})
	})

	checkNone("a Like of a post that does not exist", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeLike, activityURL, mapof.Any{vocab.PropertyObject: "https://example.com/" + primitive.NewObjectID().Hex()})
	})

	checkNone("a Like of a User, which is no Stream", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeLike, activityURL, mapof.Any{vocab.PropertyObject: test.user.ProfileURL})
	})

	checkNone("a Like with no object", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeLike, activityURL, nil)
	})

	checkNone("a Follow, which its own handler notifies", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return test.activity(vocab.ActivityTypeFollow, activityURL, mapof.Any{vocab.PropertyObject: test.user.ProfileURL})
	})

	checkNone("an activity with no type", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return svcaDocument(mapof.Any{vocab.PropertyActor: svcaActorURL})
	})

	checkNone("an empty activity", func(t *testing.T, test svcaNotifyTest) streams.Document {
		return svcaDocument(mapof.Any{})
	})
}

// TestNotifyFromActivity_EmptyProfileURL pins that a User with no profile URL is taken for the sender of an activity with no actor
func TestNotifyFromActivity_EmptyProfileURL(t *testing.T) {

	test := newSvcaNotifyTest(t)
	test.user.ProfileURL = ""
	stream := test.saveStream(t, test.user.UserID, nil)

	// An activity with no actor reads as the User's own, and is dropped
	anonymous := svcaDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeLike, vocab.PropertyObject: stream.URL})
	require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, anonymous))
	require.Empty(t, test.all(t))

	// A private activity is never DIRECT for a User with no address, so it is classified as a reaction
	like := test.activity(vocab.ActivityTypeLike, "https://remote.example/likes/1", mapof.Any{vocab.PropertyObject: stream.URL})
	require.False(t, isDirectMessage(like, &test.user))
	require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, like))
	require.Equal(t, model.NotificationTypeLike, test.only(t).Type)

	// An empty mention never names that User
	require.False(t, test.service.isThisUser("", &test.user))
	require.True(t, test.service.isThisUser("x", &model.User{ProfileURL: "x"}))
	require.False(t, test.service.isThisUser("X", &model.User{ProfileURL: "x"}))
}

// TestNotification_Notify verifies the funnel that every producer goes through
func TestNotification_Notify(t *testing.T) {

	const likeURL = "https://remote.example/likes/1"

	t.Run("a surfaced notification queues a realtime nudge and a web push", func(t *testing.T) {
		test := newSvcaNotifyTest(t)
		activity := test.activity(vocab.ActivityTypeFollow, likeURL, mapof.Any{vocab.PropertyObject: test.user.ProfileURL})
		test.user.NotificationChannels = append(test.user.NotificationChannels, model.NotificationChannelFollow)

		require.NoError(t, test.service.NotifyFollow(test.session, &test.user, activity))

		notification := test.only(t)
		require.Equal(t, model.NotificationTypeFollow, notification.Type)
		require.Equal(t, test.user.ProfileURL, notification.ObjectURL)
		require.False(t, notification.IsRead())
		require.Equal(t, model.PersonLink{
			ProfileURL: svcaActorURL,
			Name:       "Bob",
			Username:   "@bob@remote.example",
			IconURL:    "https://remote.example/bob.png",
			InboxURL:   svcaActorURL + "/inbox",
		}, notification.Actor)

		tasks := test.session.drainTasks()
		require.Len(t, tasks, 2)

		require.Equal(t, "PublishRealtimeMessage", tasks[0].Name)
		require.True(t, tasks[0].Inline)
		require.Equal(t, "example.com", tasks[0].Arguments["hostname"])
		require.Equal(t, test.user.UserID.Hex(), tasks[0].Arguments["objectId"])
		require.Equal(t, notification.NotificationID.Hex(), tasks[0].Arguments["recordId"])
		require.EqualValues(t, realtime.TopicNotification, tasks[0].Arguments["topic"])

		require.Equal(t, "SendWebPushNotification", tasks[1].Name)
		require.False(t, tasks[1].Inline)
		require.Equal(t, "example.com", tasks[1].Arguments["hostname"])
		require.Equal(t, test.user.UserID.Hex(), tasks[1].Arguments["userId"])
		require.Equal(t, notification.NotificationID.Hex(), tasks[1].Arguments["notificationId"])
	})

	t.Run("a channel the User switched off stores the notification already read, and queues nothing", func(t *testing.T) {
		test := newSvcaNotifyTest(t)
		test.user.NotificationChannels = nil
		activity := test.activity(vocab.ActivityTypeFollow, likeURL, nil)

		before := time.Now().Unix()
		require.NoError(t, test.service.NotifyFollow(test.session, &test.user, activity))

		notification := test.only(t)
		require.True(t, notification.IsRead())
		require.GreaterOrEqual(t, notification.ReadDate, before)
		require.Empty(t, test.session.taskNames())
	})

	t.Run("an actor the User follows is stamped FOLLOWING", func(t *testing.T) {
		test := newSvcaNotifyTest(t)

		following := model.NewFollowing()
		following.UserID = test.user.UserID
		following.ProfileURL = svcaActorURL
		require.NoError(t, test.session.Collection("Following").Save(&following, "test setup"))

		quote := svcaDocument(mapof.Any{vocab.PropertyID: "https://remote.example/notes/quote", vocab.PropertyContent: "<i>quoting</i> you"})
		stream := test.saveStream(t, test.user.UserID, nil)
		activity := test.activity("QuoteRequest", "https://remote.example/quotes/1", nil)

		require.NoError(t, test.service.NotifyQuote(test.session, &test.user, activity, quote, &stream))

		notification := test.only(t)
		require.Equal(t, model.NotificationTypeQuote, notification.Type)
		require.Equal(t, model.NotificationSubtypeFollowing, notification.Subtype)
		require.Equal(t, "https://remote.example/notes/quote", notification.ObjectURL)
		require.Equal(t, "quoting you", notification.ObjectSummary)
		require.Equal(t, stream.StreamID, notification.StreamID)
		require.Equal(t, []string{"PublishRealtimeMessage", "SendWebPushNotification"}, test.session.taskNames())
	})

	t.Run("a failed lookup of the follow state is read as FOLLOWING", func(t *testing.T) {
		test := newSvcaNotifyTest(t)
		test.session.fail("Following.Load")

		require.Equal(t, model.NotificationSubtypeFollowing, test.service.subtypeFor(test.session, test.user.UserID, svcaActorURL))

		test.session.heal()
		require.Equal(t, model.NotificationSubtypeNotFollowing, test.service.subtypeFor(test.session, test.user.UserID, svcaActorURL))
		require.Equal(t, model.NotificationSubtypeNotFollowing, test.service.subtypeFor(test.session, test.user.UserID, ""))
	})

	for _, action := range []string{model.RuleActionMute, model.RuleActionBlock} {
		t.Run("an actor under a "+action+" rule notifies no one", func(t *testing.T) {
			test := newSvcaNotifyTest(t)
			test.saveRule(t, action)

			require.NoError(t, test.service.NotifyFollow(test.session, &test.user, test.activity(vocab.ActivityTypeFollow, likeURL, nil)))
			require.Empty(t, test.all(t))
			require.Empty(t, test.session.taskNames())
		})
	}

	t.Run("an actor under a LABEL rule still notifies", func(t *testing.T) {
		test := newSvcaNotifyTest(t)
		test.saveRule(t, model.RuleActionLabel)

		require.NoError(t, test.service.NotifyFollow(test.session, &test.user, test.activity(vocab.ActivityTypeFollow, likeURL, nil)))
		require.Len(t, test.all(t), 1)
	})

	t.Run("a hashtag under a MUTE rule notifies no one", func(t *testing.T) {
		test := newSvcaNotifyTest(t)

		rule := model.NewRule()
		rule.UserID = test.user.UserID
		rule.Type = model.RuleTypeTag
		rule.Trigger = "spoilers"
		rule.MatchKey = model.RuleMatchKey(model.RuleTypeTag, "spoilers")
		require.NoError(t, test.session.Collection("Rule").Save(&rule, "test setup"))

		activity := test.activity(vocab.ActivityTypeCreate, likeURL, mapof.Any{
			vocab.PropertyTo: test.public(),
			vocab.PropertyObject: mapof.Any{
				vocab.PropertyID: "https://remote.example/notes/1",
				vocab.PropertyTag: []any{
					mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#Spoilers"},
					mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: test.user.ProfileURL},
				},
			},
		})

		require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, activity))
		require.Empty(t, test.all(t))
	})

	t.Run("a second activity with the same id refreshes the first record", func(t *testing.T) {
		test := newSvcaNotifyTest(t)
		stream := test.saveStream(t, test.user.UserID, nil)
		const noteURL = "https://remote.example/notes/1"
		const createURL = "https://remote.example/activities/1"

		reply := func(activityType string, content string) streams.Document {
			return test.activity(activityType, createURL, mapof.Any{
				vocab.PropertyTo: test.public(),
				vocab.PropertyObject: mapof.Any{
					vocab.PropertyID: noteURL, vocab.PropertyContent: content, vocab.PropertyInReplyTo: stream.URL,
					vocab.PropertyTag: test.mention(test.user.ProfileURL),
				},
			})
		}

		require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, reply(vocab.ActivityTypeCreate, "first draft")))
		first := test.only(t)
		require.Equal(t, model.NotificationTypeReply, first.Type)
		require.Equal(t, "first draft", first.ObjectSummary)

		// The User reads it, starts following the actor, and switches every channel off
		require.NoError(t, test.service.MarkRead(test.session, &first, 12345))

		following := model.NewFollowing()
		following.UserID = test.user.UserID
		following.ProfileURL = svcaActorURL
		require.NoError(t, test.session.Collection("Following").Save(&following, "test setup"))

		test.session.drainTasks()

		// The Update is classified as a MENTION, and refreshes the REPLY in place
		require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, reply(vocab.ActivityTypeUpdate, "second draft")))

		second := test.only(t)
		require.Equal(t, first.NotificationID, second.NotificationID)
		require.Equal(t, model.NotificationTypeReply, second.Type, "the type is kept")
		require.Equal(t, model.NotificationSubtypeNotFollowing, second.Subtype, "the follow state at first receipt is kept")
		require.Equal(t, int64(12345), second.ReadDate, "the read date is kept")
		require.Equal(t, stream.StreamID, second.StreamID)
		require.Equal(t, "second draft", second.ObjectSummary)

		// This looks wrong: a refresh of a notification that was already read nudges and pushes again
		require.Equal(t, []string{"PublishRealtimeMessage", "SendWebPushNotification"}, test.session.taskNames())
	})

	t.Run("activities with no id are never merged", func(t *testing.T) {
		test := newSvcaNotifyTest(t)

		require.NoError(t, test.service.NotifyFollow(test.session, &test.user, test.activity(vocab.ActivityTypeFollow, "", nil)))
		require.NoError(t, test.service.NotifyFollow(test.session, &test.user, test.activity(vocab.ActivityTypeFollow, "", nil)))

		all := test.all(t)
		require.Len(t, all, 2)
		require.Empty(t, all[0].ActivityID)
	})

	t.Run("an actor named only by URL, which cannot be loaded, is stored empty", func(t *testing.T) {
		test := newSvcaNotifyTest(t)
		activity := svcaDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeFollow, vocab.PropertyID: likeURL, vocab.PropertyActor: svcaActorURL})

		require.NoError(t, test.service.NotifyFollow(test.session, &test.user, activity))

		// This looks wrong: the activity names its actor, and the notification keeps not even that address
		require.Equal(t, model.PersonLink{}, test.only(t).Actor)
	})
}

// TestNotification_Notify_Errors verifies that each failure inside the funnel is wrapped and returned
func TestNotification_Notify_Errors(t *testing.T) {

	// checkErr defines one failed method, and the message that notify wraps it in
	checkErr := func(name string, fault string, wantMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := newSvcaNotifyTest(t)
			test.session.fail(fault)

			err := test.service.NotifyFollow(test.session, &test.user, test.activity(vocab.ActivityTypeFollow, "https://remote.example/follows/1", nil))
			svcaRequireFault(t, err)
			require.Equal(t, "service.Notification.notify", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
			require.Empty(t, test.session.taskNames())

			test.session.heal()
			require.Empty(t, test.all(t))
		})
	}

	checkErr("a failed rule query", "Rule.Query", "Checking notification rules")
	checkErr("a failed lookup of the earlier notification", "Notification.Load", "Loading/create notification")
	checkErr("a failed save", "Notification.Save", "Saving notification")

	t.Run("a notification the schema refuses is not saved", func(t *testing.T) {
		test := newSvcaNotifyTest(t)
		activity := test.activity(vocab.ActivityTypeFollow, "not a url", nil)

		err := test.service.NotifyFollow(test.session, &test.user, activity)
		require.Error(t, err)
		require.Equal(t, "Saving notification", derp.Message(err))
		require.Empty(t, test.all(t))
	})
}

// TestNotification_RemoveForActivity verifies which Notifications an Undo or a Delete takes back
func TestNotification_RemoveForActivity(t *testing.T) {

	const likeURL = "https://remote.example/likes/1"
	const noteURL = "https://remote.example/notes/1"

	// seeded returns a test that has stored a FOLLOW, a LIKE, and a MENTION from the sending actor
	seeded := func(t *testing.T) svcaNotifyTest {
		t.Helper()
		test := newSvcaNotifyTest(t)
		stream := test.saveStream(t, test.user.UserID, nil)

		require.NoError(t, test.service.NotifyFollow(test.session, &test.user, test.activity(vocab.ActivityTypeFollow, "https://remote.example/follows/1", nil)))
		require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, test.activity(vocab.ActivityTypeLike, likeURL, mapof.Any{vocab.PropertyObject: stream.URL})))
		require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, test.activity(vocab.ActivityTypeCreate, "https://remote.example/activities/1", mapof.Any{
			vocab.PropertyTo:     test.public(),
			vocab.PropertyObject: mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyTag: test.mention(test.user.ProfileURL)},
		})))

		require.Len(t, test.all(t), 3)
		return test
	}

	// types returns the type of every Notification that remains, sorted
	types := func(t *testing.T, test svcaNotifyTest) []string {
		result := make([]string, 0)
		for _, notification := range test.all(t) {
			result = append(result, notification.Type)
		}
		slices.Sort(result)
		return result
	}

	// check defines one Undo or Delete, and the types that remain after it
	check := func(name string, activityType string, object any, want ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := seeded(t)
			activity := test.activity(activityType, "https://remote.example/undo/1", mapof.Any{vocab.PropertyObject: object})
			require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, activity))
			require.Equal(t, want, types(t, test))
		})
	}

	follow := mapof.Any{vocab.PropertyType: vocab.ActivityTypeFollow, vocab.PropertyActor: svcaActorURL}

	check("an Undo of a Follow removes the FOLLOW by its actor", vocab.ActivityTypeUndo, follow, model.NotificationTypeLike, model.NotificationTypeMention)
	check("a Delete of a Follow removes the FOLLOW too", vocab.ActivityTypeDelete, follow, model.NotificationTypeLike, model.NotificationTypeMention)
	check("an Undo of a Like removes it by its id", vocab.ActivityTypeUndo, mapof.Any{vocab.PropertyID: likeURL, vocab.PropertyType: vocab.ActivityTypeLike}, model.NotificationTypeFollow, model.NotificationTypeMention)
	check("an Undo that names the Like by URL removes it", vocab.ActivityTypeUndo, likeURL, model.NotificationTypeFollow, model.NotificationTypeMention)
	check("a Delete of a post removes the MENTION that points at it", vocab.ActivityTypeDelete, mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyType: vocab.ObjectTypeTombstone}, model.NotificationTypeFollow, model.NotificationTypeLike)
	check("an Undo of a post leaves the MENTION, because only its activity id is tried", vocab.ActivityTypeUndo, mapof.Any{vocab.PropertyID: noteURL}, model.NotificationTypeFollow, model.NotificationTypeLike, model.NotificationTypeMention)
	check("an Undo with no object removes nothing", vocab.ActivityTypeUndo, mapof.Any{}, model.NotificationTypeFollow, model.NotificationTypeLike, model.NotificationTypeMention)
	check("a Delete of something unknown removes nothing", vocab.ActivityTypeDelete, "https://remote.example/unknown", model.NotificationTypeFollow, model.NotificationTypeLike, model.NotificationTypeMention)

	t.Run("an Undo of a Follow by an actor with no id removes nothing", func(t *testing.T) {
		test := seeded(t)
		activity := svcaDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeUndo, vocab.PropertyActor: mapof.Any{vocab.PropertyName: "Nobody"}, vocab.PropertyObject: follow})
		require.NoError(t, test.service.NotifyFromActivity(test.session, &test.user, activity))
		require.Len(t, test.all(t), 3)
	})

	t.Run("another User's notifications are left alone", func(t *testing.T) {
		test := seeded(t)
		other := model.NewUser()
		other.ProfileURL = "https://example.com/@" + other.UserID.Hex()
		activity := test.activity(vocab.ActivityTypeUndo, "", mapof.Any{vocab.PropertyObject: follow})
		require.NoError(t, test.service.NotifyFromActivity(test.session, &other, activity))
		require.Len(t, test.all(t), 3)
	})

	// checkErr defines one failed method during an Undo or Delete, and the message it is wrapped in
	checkErr := func(name string, fault string, activityType string, object any, wantMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := seeded(t)
			test.session.fail(fault)
			activity := test.activity(activityType, "", mapof.Any{vocab.PropertyObject: object})

			err := test.service.NotifyFromActivity(test.session, &test.user, activity)
			svcaRequireFault(t, err)
			require.Equal(t, "service.Notification.removeForActivity", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
		})
	}

	checkErr("a failed FOLLOW query", "Notification.Iterator", vocab.ActivityTypeUndo, follow, "Deleting FOLLOW notification by actor")
	checkErr("a failed lookup by activity id", "Notification.Load", vocab.ActivityTypeUndo, likeURL, "Deleting notification by activityId")
	checkErr("a failed query by object URL", "Notification.Iterator", vocab.ActivityTypeDelete, noteURL, "Deleting notification by objectUrl")
}

// TestActorPersonLink verifies what is copied from each shape of actor
func TestActorPersonLink(t *testing.T) {

	// check defines one actor value, and the link it becomes
	check := func(name string, actor any, want model.PersonLink) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			activity := svcaDocument(mapof.Any{vocab.PropertyActor: actor})
			require.Equal(t, want, actorPersonLink(activity.Actor()))
		})
	}

	check("an actor with every property", mapof.Any{
		vocab.PropertyID: svcaActorURL, vocab.PropertyName: "Bob", vocab.PropertyPreferredUsername: "bob",
		vocab.PropertyImage: "https://remote.example/banner.png",
		vocab.PropertyInbox: svcaActorURL + "/inbox", "email": "bob@remote.example",
	}, model.PersonLink{
		ProfileURL: svcaActorURL, Name: "Bob", Username: "@bob@remote.example",
		IconURL: "https://remote.example/banner.png", InboxURL: svcaActorURL + "/inbox", EmailAddress: "bob@remote.example",
	})

	check("an actor with no username is named by its id", mapof.Any{vocab.PropertyID: svcaActorURL},
		model.PersonLink{ProfileURL: svcaActorURL, Username: svcaActorURL})

	check("a username with no id has no host", mapof.Any{vocab.PropertyPreferredUsername: "bob"},
		model.PersonLink{Username: "@bob@"})

	// This looks wrong: a failed load loses the address that the activity itself gave
	check("an actor that is only a URL, and cannot be loaded", svcaActorURL, model.PersonLink{})

	check("no actor at all", nil, model.PersonLink{})
	check("an actor that is a number", 42, model.PersonLink{})
	check("an actor with properties of the wrong type", mapof.Any{vocab.PropertyID: 7, vocab.PropertyName: []any{}, vocab.PropertyInbox: false},
		model.PersonLink{ProfileURL: "7", Username: "7"})

	t.Run("the first of several actors is used", func(t *testing.T) {
		activity := svcaDocument(mapof.Any{vocab.PropertyActor: []any{
			mapof.Any{vocab.PropertyID: svcaActorURL, vocab.PropertyName: "Bob"},
			mapof.Any{vocab.PropertyID: "https://remote.example/@carol", vocab.PropertyName: "Carol"},
		}})
		link := actorPersonLink(activity.Actor())
		require.Equal(t, svcaActorURL, link.ProfileURL)
		require.Equal(t, "Bob", link.Name)
	})
}

// TestIsDirectMessage_Addressing verifies that only a private activity that names the User is a direct message
func TestIsDirectMessage_Addressing(t *testing.T) {

	user := model.NewUser()
	user.ProfileURL = "https://example.com/@alice"

	// check defines one activity, and whether it is a direct message to the User
	check := func(name string, activity mapof.Any, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, isDirectMessage(svcaDocument(activity), &user))
		})
	}

	me := []any{user.ProfileURL}
	public := []any{vocab.NamespaceActivityStreamsPublic}

	check("addressed to the User in to", mapof.Any{vocab.PropertyTo: me}, true)
	check("addressed to the User in cc", mapof.Any{vocab.PropertyCC: user.ProfileURL}, true)
	check("addressed to the User in bcc", mapof.Any{vocab.PropertyBCC: me}, true)
	check("addressed to the User only on the object", mapof.Any{vocab.PropertyObject: mapof.Any{vocab.PropertyTo: me}}, true)
	check("addressed to the User as an object", mapof.Any{vocab.PropertyTo: []any{mapof.Any{vocab.PropertyID: user.ProfileURL}}}, true)
	check("addressed to the User and to others", mapof.Any{vocab.PropertyTo: []any{"https://remote.example/@carol", user.ProfileURL}}, true)

	check("public, and addressed to the User", mapof.Any{vocab.PropertyTo: public, vocab.PropertyCC: me}, false)
	check("public in the short spelling", mapof.Any{vocab.PropertyTo: []any{"as:Public"}, vocab.PropertyCC: me}, false)
	check("addressed to a followers collection", mapof.Any{vocab.PropertyTo: []any{"https://remote.example/@bob/followers"}}, false)
	check("addressed to the User's own followers collection", mapof.Any{vocab.PropertyTo: []any{user.ProfileURL + "/pub/followers"}}, false)
	check("addressed in another letter case", mapof.Any{vocab.PropertyTo: []any{"https://example.com/@ALICE"}}, false)
	check("addressed to no one", mapof.Any{}, false)
	check("the object is only a URL", mapof.Any{vocab.PropertyObject: "https://remote.example/notes/1"}, false)

	// This looks wrong: a private wrapper around a public object still reads as a direct message
	check("a private activity whose object is public and names the User", mapof.Any{
		vocab.PropertyObject: mapof.Any{vocab.PropertyTo: public, vocab.PropertyCC: me},
	}, true)

	t.Run("a User with no profile URL receives no direct message", func(t *testing.T) {
		nobody := model.NewUser()
		require.False(t, isDirectMessage(svcaDocument(mapof.Any{vocab.PropertyTo: []any{""}}), &nobody))
	})
}

// TestMessageCodec_MediaTypes verifies that only the MLS media type marks a message as encrypted
func TestMessageCodec_MediaTypes(t *testing.T) {

	// check defines one media type value, and the codec it is read as
	check := func(name string, mediaType any, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			object := mapof.Any{}
			if mediaType != nil {
				object[vocab.PropertyMediaType] = mediaType
			}
			require.Equal(t, want, messageCodec(svcaDocument(object)))
		})
	}

	check("message/mls is MLS", "message/mls", model.NotificationSubtypeMLS)
	check("no media type is plaintext", nil, model.NotificationSubtypePlaintext)
	check("an empty media type is plaintext", "", model.NotificationSubtypePlaintext)
	check("text/html is plaintext", "text/html", model.NotificationSubtypePlaintext)
	check("another letter case is plaintext", "Message/MLS", model.NotificationSubtypePlaintext)
	check("a parameter makes it plaintext", "message/mls; charset=utf-8", model.NotificationSubtypePlaintext)
	check("a number is plaintext", 42, model.NotificationSubtypePlaintext)

	require.Equal(t, model.NotificationSubtypePlaintext, messageCodec(streams.NilDocument()))
}

// TestObjectSummary verifies which property becomes the summary, and that it is plain text
func TestObjectSummary(t *testing.T) {

	// check defines one object, and its summary
	check := func(name string, object mapof.Any, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, objectSummary(svcaDocument(object)))
		})
	}

	check("the name comes first", mapof.Any{vocab.PropertyName: "Name", vocab.PropertyContent: "Content", vocab.PropertySummary: "Summary"}, "Name")
	check("then the content", mapof.Any{vocab.PropertyContent: "Content", vocab.PropertySummary: "Summary"}, "Content")
	check("then the summary", mapof.Any{vocab.PropertySummary: "Summary"}, "Summary")
	check("an empty name falls through", mapof.Any{vocab.PropertyName: "", vocab.PropertyContent: "Content"}, "Content")
	check("an object with none of them", mapof.Any{}, "")
	check("tags are removed from each", mapof.Any{vocab.PropertyName: "<script>alert(1)</script><b>Bold</b>"}, "Bold")

	check("a name that is only a tag falls through, because hannibal reads it as empty", mapof.Any{vocab.PropertyName: "<br>", vocab.PropertyContent: "Content"}, "Content")

	// This looks wrong: a name of only spaces wins, and leaves the summary empty
	check("a name that is only spaces hides the content", mapof.Any{vocab.PropertyName: "   ", vocab.PropertyContent: "Content"}, "")

	require.Equal(t, "", objectSummary(streams.NilDocument()))
}

// TestPlainText_EdgeCases covers the values that the TestPlainText tests above leave out
func TestPlainText_EdgeCases(t *testing.T) {

	// check defines one value, and the plain text it becomes
	check := func(name string, value string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, plainText(value))
		})
	}

	exact := strings.Repeat("é", objectSummaryMaxLength)

	check("an empty value", "", "")
	check("only spaces", " \t\n ", "")
	check("a value at the maximum is kept whole", exact, exact)
	check("one rune over is cut, and marked", exact+"é", exact+"…")
	check("the cut counts runes, not bytes", strings.Repeat("世", objectSummaryMaxLength+5), strings.Repeat("世", objectSummaryMaxLength)+"…")
	check("spaces before the cut are trimmed", strings.Repeat("a", objectSummaryMaxLength-1)+" bcd", strings.Repeat("a", objectSummaryMaxLength-1)+"…")
	check("an unclosed tag is removed with what follows", "before <b unclosed", "before")
	check("a comment is removed", "a<!-- hidden -->b", "ab")
	check("a script is removed with its body", "a<script>alert(1)</script>b", "ab")
	check("a double-escaped entity is unescaped once", "&amp;lt;b&amp;gt;", "&lt;b&gt;")

	// The result is stored as text, so an escaped tag comes back as text that looks like a tag
	check("an escaped tag becomes a literal tag", "&lt;script&gt;alert(1)&lt;/script&gt;", "<script>alert(1)</script>")
}

// FuzzPlainText verifies that a summary is never longer than its limit, and never has outer spaces
func FuzzPlainText(f *testing.F) {

	for _, seed := range []string{"", "plain", "<b>bold</b>", "&amp;lt;", "&lt;script&gt;", strings.Repeat("é", 250), "a<!-- x -->b", "\xff\xfe", "   ", "<", "&#x3c;&#0;"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {

		result := plainText(value)

		require.LessOrEqual(t, utf8.RuneCountInString(result), objectSummaryMaxLength+1)
		require.Equal(t, strings.TrimSpace(strings.TrimSuffix(result, "…")), strings.TrimSuffix(result, "…"))

		// A value over the limit is always marked as cut
		if utf8.RuneCountInString(result) == objectSummaryMaxLength+1 {
			require.True(t, strings.HasSuffix(result, "…"))
		}
	})
}

// FuzzNotifyClassifiers verifies that the pure classifiers accept any activity without a panic
func FuzzNotifyClassifiers(f *testing.F) {

	f.Add("Create", "https://remote.example/@bob", "https://example.com/@alice", "message/mls", "name", "content")
	f.Add("", "", "", "", "", "")
	f.Add("Like", "\xff", "as:Public", "text/html", "<b>", "&amp;")
	f.Add("Undo", "https://example.com/@alice", "https://www.w3.org/ns/activitystreams#Public", "", "", "")

	f.Fuzz(func(t *testing.T, activityType string, actor string, recipient string, mediaType string, name string, content string) {

		user := model.NewUser()
		user.ProfileURL = "https://example.com/@alice"

		activity := svcaDocument(map[string]any{
			vocab.PropertyType:  activityType,
			vocab.PropertyActor: actor,
			vocab.PropertyTo:    []any{recipient},
			vocab.PropertyObject: map[string]any{
				vocab.PropertyMediaType: mediaType,
				vocab.PropertyName:      name,
				vocab.PropertyContent:   content,
			},
		})

		// A direct message is never public, and always names the User
		if isDirectMessage(activity, &user) {
			require.False(t, activity.IsPublic())
			require.Equal(t, user.ProfileURL, recipient)
		}

		require.Contains(t, []string{model.NotificationSubtypeMLS, model.NotificationSubtypePlaintext}, messageCodec(activity.Object()))
		require.Contains(t, []string{model.NotificationTypeLike, model.NotificationTypeDislike, model.NotificationTypeAnnounce}, reactionType(activityType))
		require.LessOrEqual(t, utf8.RuneCountInString(objectSummary(activity.Object())), objectSummaryMaxLength+1)

		// The actor is a bare URL that cannot be loaded, so nothing is known about it
		require.Equal(t, model.PersonLink{}, actorPersonLink(activity.Actor()))

		for _, key := range notificationMatchKeys(activity) {
			require.NotEmpty(t, key)
		}
	})
}
