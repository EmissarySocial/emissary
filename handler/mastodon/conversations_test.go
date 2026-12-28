package mastodon

import (
	"net/http"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// message builds a direct-message notification from a sender, optionally already read.
func message(actorURL string, text string, created int64, read bool) model.Notification {

	notification := model.NewNotification()
	notification.Type = model.NotificationTypeDirect
	notification.Actor = model.PersonLink{ProfileURL: actorURL, Name: "Sender", Username: "@sender@example.com"}
	notification.ObjectURL = actorURL + "/statuses/" + text
	notification.ObjectSummary = text
	notification.CreateDate = created

	if read {
		notification.ReadDate = created + 1
	}

	return notification
}

// TestGroupConversations_OneConversationPerSender confirms messages are grouped by sender, newest conversation first.
func TestGroupConversations_OneConversationPerSender(t *testing.T) {

	// Newest first, as the query returns them
	messages := []model.Notification{
		message("https://a.example.com/@amy", "amy-3", 300, true),
		message("https://b.example.com/@bo", "bo-2", 250, true),
		message("https://a.example.com/@amy", "amy-1", 100, true),
	}

	groups := groupConversations(messages, 20)

	require.Len(t, groups, 2)
	require.Equal(t, "https://a.example.com/@amy", groups[0].ActorURL)
	require.Equal(t, "amy-3", groups[0].Latest.ObjectSummary, "the latest message stands for the conversation")
	require.Equal(t, "https://b.example.com/@bo", groups[1].ActorURL)
	require.False(t, groups[0].Unread)
}

// TestGroupConversations_UnreadAndLimits covers an older unread message, the page limit, and a sender with no address.
func TestGroupConversations_UnreadAndLimits(t *testing.T) {

	messages := []model.Notification{
		message("https://a.example.com/@amy", "amy-3", 300, true),
		message("https://b.example.com/@bo", "bo-2", 250, true),
		message("https://a.example.com/@amy", "amy-1", 100, false),
		message("https://c.example.com/@cy", "cy-0", 50, true),
		message("", "nobody", 40, true),
	}

	groups := groupConversations(messages, 20)

	require.Len(t, groups, 3, "a sender with no address cannot be shown")
	require.True(t, groups[0].Unread, "an older unread message makes the whole conversation unread")
	require.False(t, groups[1].Unread)

	limited := groupConversations(messages, 2)

	require.Len(t, limited, 2)
	require.True(t, limited[0].Unread, "messages beyond the limit from a conversation already shown still count")
	require.Empty(t, groupConversations(nil, 20))
}

// TestConversationID_RoundTrips confirms an ID returns the profile address it was made from, and rejects anything else.
func TestConversationID_RoundTrips(t *testing.T) {

	id := encodeConversationID("https://mastodon.social/ap/users/117111409165181205")
	require.Equal(t, "c_", id[:2])

	address, ok := decodeConversationID(id)
	require.True(t, ok)
	require.Equal(t, "https://mastodon.social/ap/users/117111409165181205", address)

	for _, bad := range []string{"", "c_", "u_aHR0cHM6Ly9leGFtcGxl", "c_!!not-base64!!", "6aa2785d2d042f4e8b90227e"} {
		_, ok := decodeConversationID(bad)
		require.False(t, ok, bad)
	}
}

// TestDirectMessageStatus_UsesTheSavedText confirms the stand-in status is direct, dated, and safe to display.
func TestDirectMessageStatus_UsesTheSavedText(t *testing.T) {

	notification := message("https://a.example.com/@amy", "<b>hi</b> & bye", 1790000000000, false)
	account := object.Account{ID: "u_abc", Acct: "amy@a.example.com"}

	status := directMessageStatus(notification, account)

	require.Equal(t, "direct", status.Visibility)
	require.Equal(t, model.EncodeRemoteStatusID(notification.ObjectURL), status.ID)
	require.Equal(t, "<p>&lt;b&gt;hi&lt;/b&gt; &amp; bye</p>", status.Content, "the saved text is plain text, so it is escaped")
	require.Equal(t, "<b>hi</b> & bye", status.Text)
	require.Equal(t, account, status.Account)
	require.Equal(t, "2026-09-21T14:13:20.000Z", status.CreatedAt)
}

// sent builds a direct message the User sent to a recipient
func sent(recipientURL string, text string, created int64) sentMessage {
	return sentMessage{RecipientURL: recipientURL, Date: created, Note: mapof.Any{vocab.PropertyContent: text}}
}

// TestAddSentMessages_NewerSentMessageLeads confirms a reply the User sent after the last received
// message stands for the conversation, and an older one does not
func TestAddSentMessages_NewerSentMessageLeads(t *testing.T) {

	groups := groupConversations([]model.Notification{
		message("https://a.example.com/@amy", "amy-2", 200, true),
		message("https://b.example.com/@bo", "bo-1", 100, true),
	}, 20)

	groups = addSentMessages(groups, []sentMessage{
		sent("https://b.example.com/@bo", "to-bo-3", 300),
		sent("https://a.example.com/@amy", "to-amy-0", 50),
	}, 20)

	require.Len(t, groups, 2)
	require.Equal(t, "https://b.example.com/@bo", groups[0].ActorURL, "the conversation with the newest message comes first")
	require.NotNil(t, groups[0].Sent)
	require.Equal(t, "to-bo-3", groups[0].Sent.Note[vocab.PropertyContent])
	require.Equal(t, "https://a.example.com/@amy", groups[1].ActorURL)
	require.Nil(t, groups[1].Sent, "an older sent message does not replace the latest received one")
}

// TestAddSentMessages_OnlySent confirms a person the User has only messaged gets a conversation,
// within the page limit
func TestAddSentMessages_OnlySent(t *testing.T) {

	groups := addSentMessages([]conversationGroup{}, []sentMessage{
		sent("https://c.example.com/@cy", "to-cy-2", 200),
		sent("https://c.example.com/@cy", "to-cy-1", 100),
		sent("https://d.example.com/@di", "to-di-1", 150),
	}, 20)

	require.Len(t, groups, 2)
	require.Equal(t, "https://c.example.com/@cy", groups[0].ActorURL)
	require.Equal(t, "to-cy-2", groups[0].Sent.Note[vocab.PropertyContent], "the newest sent message stands for the conversation")
	require.False(t, groups[0].Unread, "a sent message is never unread")
	require.Equal(t, "https://d.example.com/@di", groups[1].ActorURL)

	limited := addSentMessages([]conversationGroup{}, []sentMessage{sent("https://c.example.com/@cy", "x", 2), sent("https://d.example.com/@di", "y", 1)}, 1)
	require.Len(t, limited, 1)
}

// TestSentTo keeps only the messages sent to the named person
func TestSentTo(t *testing.T) {

	sent := []sentMessage{
		{RecipientURL: "https://a.example/alice", Date: 3},
		{RecipientURL: "https://b.example/bob", Date: 2},
		{RecipientURL: "https://a.example/alice", Date: 1},
	}

	result := sentTo(sent, "https://a.example/alice")
	require.Len(t, result, 2)
	require.Equal(t, int64(3), result[0].Date)
	require.Equal(t, int64(1), result[1].Date)

	require.Empty(t, sentTo(sent, "https://c.example/carol"))
}

// TestConversationGroup_LatestDate confirms the newer of the received and sent messages dates the conversation
func TestConversationGroup_LatestDate(t *testing.T) {

	received := message("https://a.example/@amy", "hi", 100, true)

	require.Equal(t, int64(100), conversationGroup{Latest: received}.latestDate(), "no sent message")
	require.Equal(t, int64(100), conversationGroup{Latest: received, Sent: &sentMessage{Date: 99}}.latestDate())
	require.Equal(t, int64(100), conversationGroup{Latest: received, Sent: &sentMessage{Date: 100}}.latestDate(), "a tie goes to the received message")
	require.Equal(t, int64(101), conversationGroup{Latest: received, Sent: &sentMessage{Date: 101}}.latestDate())
	require.Equal(t, int64(0), conversationGroup{}.latestDate(), "an empty conversation has no date")
	require.Equal(t, int64(-5), conversationGroup{Latest: message("x", "y", -5, true), Sent: &sentMessage{Date: -9}}.latestDate())
}

// TestGroupConversations_OddLimits confirms a zero or negative limit admits no conversation at all
func TestGroupConversations_OddLimits(t *testing.T) {

	messages := []model.Notification{
		message("https://a.example/@amy", "one", 300, false),
		message("", "no sender", 250, false),
		message("https://b.example/@bo", "two", 200, true),
	}

	require.Empty(t, groupConversations(messages, 0))
	require.Empty(t, groupConversations(messages, -1))

	groups := groupConversations(messages, 1)
	require.Len(t, groups, 1)
	require.Equal(t, "https://a.example/@amy", groups[0].ActorURL)
	require.True(t, groups[0].Unread)

	require.Len(t, groupConversations(messages, 1<<30), 2, "a message with no sender starts no conversation")
}

// TestAddSentMessages_OddLimits confirms sent messages never push the list past its limit, whatever it is
func TestAddSentMessages_OddLimits(t *testing.T) {

	sentMessages := []sentMessage{sent("https://a.example/@amy", "newer", 300), sent("https://a.example/@amy", "older", 100), sent("", "to nobody", 50)}

	require.Empty(t, addSentMessages(nil, sentMessages, 0))
	require.Empty(t, addSentMessages(nil, sentMessages, -1))
	require.Empty(t, addSentMessages(nil, nil, 20))

	// A recipient with an empty address still gets a conversation, which looks wrong but is harmless
	groups := addSentMessages(nil, sentMessages, 20)
	require.Len(t, groups, 2)
	require.Equal(t, "https://a.example/@amy", groups[0].ActorURL)
	require.Equal(t, int64(300), groups[0].Sent.Date, "only the newest sent message stands for the conversation")
	require.Empty(t, groups[1].ActorURL)
}

// m1SentNote saves a direct Note that a User sent to one or more recipients, with a known date
func m1SentNote(t *testing.T, site *m1Site, user model.User, content string, created int64, recipients ...string) model.Object {

	t.Helper()

	record := model.NewObject()
	record.UserID = user.UserID
	record.Permissions = recipients
	record.Value = mapof.Any{
		vocab.PropertyType:      vocab.ObjectTypeNote,
		vocab.PropertyID:        site.factory.Host() + "/@" + user.UserID.Hex() + "/pub/objects/" + record.ObjectID.Hex(),
		vocab.PropertyContent:   content,
		vocab.PropertyPublished: "2026-01-02T03:04:05Z",
	}

	// Saved twice, because the first save stamps the create date with the current time
	session := site.session(t)
	m1Save(t, session, "Object", &record)
	record.CreateDate = created
	m1Save(t, session, "Object", &record)

	return record
}

// TestConversations covers the conversation endpoints against real notifications and sent notes
func TestConversations(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	amyURL := remote.actor("amy")
	boURL := remote.actor("bo")
	ghostURL := m1DeadURL
	amyNote := remote.note("/notes/amy-1", amyURL, "<p>from amy</p>", nil)

	list := GetConversations(site.server)

	t.Run("a User with no direct messages has no conversations", func(t *testing.T) {
		conversations, pageInfo, err := list(m1Auth(alice), txn.GetConversations{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, conversations)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// amy wrote twice (one read), a ghost wrote once, bo was only written to, and one message is encrypted
	amyOld := site.directMessage(t, alice, amyURL, remote.url("/notes/amy-0"), "old from amy", 1000)
	amyOld.ReadDate = 5
	m1Save(t, session, "Notification", &amyOld)
	amyNew := site.directMessage(t, alice, amyURL, amyNote, "summary of amy's note", 3000)
	ghostMessage := site.directMessage(t, alice, ghostURL, "http://127.0.0.1:1/notes/ghost-1", "boo <b>there</b>", 2000)

	encrypted := site.directMessage(t, alice, remote.url("/users/secret"), remote.url("/notes/secret"), "cannot be shown", 9000)
	encrypted.Subtype = model.NotificationSubtypeMLS
	m1Save(t, session, "Notification", &encrypted)

	m1SentNote(t, site, alice, "<p>to bo</p>", 4000, boURL)
	m1SentNote(t, site, alice, "<p>reply to the ghost</p>", 2500, ghostURL)
	m1SentNote(t, site, alice, "<p>older reply to amy</p>", 1500, amyURL)
	m1SentNote(t, site, bob, "<p>bob's own note</p>", 9999, amyURL)

	t.Run("one conversation per person, newest first, with the right last message", func(t *testing.T) {
		conversations, pageInfo, err := list(m1Auth(alice), txn.GetConversations{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, toot.PageInfo{}, pageInfo, "the list is always one page")
		require.Len(t, conversations, 3, "the encrypted message starts no conversation")

		// bo was only ever written to
		require.Equal(t, encodeConversationID(boURL), conversations[0].ID)
		require.False(t, conversations[0].Unread)
		require.Equal(t, "bo", conversations[0].Accounts[0].Username)
		require.Equal(t, "<p>to bo</p>", conversations[0].LastStatus.Content)
		require.Equal(t, alice.UserID.Hex(), conversations[0].LastStatus.Account.ID, "the sent note is the User's own")
		require.Equal(t, "direct", conversations[0].LastStatus.Visibility)

		// amy's newest message is newer than the reply, and can be fetched
		require.Equal(t, encodeConversationID(amyURL), conversations[1].ID)
		require.True(t, conversations[1].Unread)
		require.Equal(t, "Remote amy", conversations[1].Accounts[0].DisplayName)
		require.Equal(t, "<p>from amy</p>", conversations[1].LastStatus.Content)
		require.Equal(t, amyNote, conversations[1].LastStatus.URI)
		require.Equal(t, "direct", conversations[1].LastStatus.Visibility, "even though the note itself is public")

		// the reply to the ghost is newer than what the ghost wrote
		require.Equal(t, encodeConversationID(ghostURL), conversations[2].ID)
		require.True(t, conversations[2].Unread)
		require.Equal(t, "<p>reply to the ghost</p>", conversations[2].LastStatus.Content)
		require.Equal(t, "Sender", conversations[2].Accounts[0].DisplayName, "an unreachable sender is described by the notification")
	})

	t.Run("the limit keeps the first conversations found, received before sent", func(t *testing.T) {
		conversations, _, err := list(m1Auth(alice), txn.GetConversations{Host: site.host, Limit: 1})
		require.NoError(t, err)
		require.Len(t, conversations, 1)
		require.Equal(t, encodeConversationID(amyURL), conversations[0].ID, "bo is newer, but a received message claims the only place")

		conversations, _, err = list(m1Auth(alice), txn.GetConversations{Host: site.host, Limit: 1 << 40, MaxID: "ignored", MinID: "ignored"})
		require.NoError(t, err)
		require.Len(t, conversations, 3, "the cursors are not read")
	})

	t.Run("a message that cannot be fetched is shown from the saved notification", func(t *testing.T) {
		conversation, err := conversationForActor(site.factory, session, m1Auth(bob), ghostURL)
		require.True(t, derp.IsNotFound(err), "bob has no messages with the ghost")
		require.Equal(t, object.Conversation{}, conversation)

		site.directMessage(t, bob, ghostURL, "http://127.0.0.1:1/notes/ghost-2", "boo <b>bob</b>", 7000)

		conversation, err = conversationForActor(site.factory, session, m1Auth(bob), ghostURL)
		require.NoError(t, err)
		require.Equal(t, encodeConversationID(ghostURL), conversation.ID)
		require.True(t, conversation.Unread)
		require.Equal(t, "<p>boo &lt;b&gt;bob&lt;/b&gt;</p>", conversation.LastStatus.Content)
		require.Equal(t, "boo <b>bob</b>", conversation.LastStatus.Text)
		require.Equal(t, model.EncodeRemoteStatusID("http://127.0.0.1:1/notes/ghost-2"), conversation.LastStatus.ID)
		require.Equal(t, "direct", conversation.LastStatus.Visibility)
	})

	t.Run("conversationForActor builds a conversation from sent messages alone", func(t *testing.T) {
		conversation, err := conversationForActor(site.factory, session, m1Auth(alice), boURL)
		require.NoError(t, err)
		require.Equal(t, encodeConversationID(boURL), conversation.ID)
		require.Equal(t, "<p>to bo</p>", conversation.LastStatus.Content)

		// A person nobody can reach, and who never wrote, is described by address alone
		m1SentNote(t, site, bob, "<p>into the void</p>", 100, "http://127.0.0.1:1/users/void")
		conversation, err = conversationForActor(site.factory, session, m1Auth(bob), "http://127.0.0.1:1/users/void")
		require.NoError(t, err)
		require.Equal(t, "void", conversation.Accounts[0].Username)
		require.Equal(t, "<p>into the void</p>", conversation.LastStatus.Content)
	})

	t.Run("conversationForActor fails for a caller who is not a User, and on a database failure", func(t *testing.T) {
		stranger := model.Authorization{UserID: primitive.NewObjectID()}
		_, err := conversationForActor(site.factory, session, stranger, amyURL)
		require.True(t, derp.IsNotFound(err))

		// A caller with messages but no User record gets as far as the User load
		phantom := model.User{UserID: primitive.NewObjectID()}
		site.directMessage(t, phantom, amyURL, amyNote, "to nobody", 100)
		_, err = conversationForActor(site.factory, session, m1Auth(phantom), amyURL)
		m1RequireFailure(t, err, "Loading user")

		_, err = conversationForActor(site.factory, site.deadSession(t), m1Auth(alice), amyURL)
		m1RequireFailure(t, err, "Querying direct messages")

		_, err = sentDirectMessages(site.factory, site.deadSession(t), alice.UserID)
		m1RequireFailure(t, err, "Querying sent messages")
	})

	t.Run("sentDirectMessages lists one entry per recipient, newest first, for that User only", func(t *testing.T) {
		m1SentNote(t, site, bob, "<p>to two people</p>", 20000, amyURL, boURL)

		messages, err := sentDirectMessages(site.factory, session, bob.UserID)
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(messages), 3)
		require.Equal(t, sentMessage{RecipientURL: amyURL, Date: 20000, Note: messages[0].Note}, messages[0])
		require.Equal(t, boURL, messages[1].RecipientURL)
		require.Equal(t, "<p>to two people</p>", messages[0].Note.GetString(vocab.PropertyContent))

		none, err := sentDirectMessages(site.factory, session, primitive.NewObjectID())
		require.NoError(t, err)
		require.Equal(t, []sentMessage{}, none)
	})

	t.Run("marking a conversation read marks every unread message from that person", func(t *testing.T) {
		_, err := PostConversationRead(site.server)(m1Auth(alice), txn.PostConversationRead{Host: site.host, ID: encodeConversationID(amyURL)})
		require.NoError(t, err)

		messages, err := conversationMessages(site.factory, session, m1Auth(alice), encodeConversationID(amyURL))
		require.NoError(t, err)
		require.Len(t, messages, 2)

		for _, message := range messages {
			require.True(t, message.IsRead())
		}

		require.Equal(t, int64(5), messages[1].ReadDate, "a message already read keeps its date")

		ghost, err := conversationMessages(site.factory, session, m1Auth(alice), encodeConversationID(ghostURL))
		require.NoError(t, err)
		require.True(t, ghost[0].NotRead(), "other conversations are untouched")
		require.Equal(t, ghostMessage.NotificationID, ghost[0].NotificationID)

		// A second call finds nothing left to mark
		_, err = PostConversationRead(site.server)(m1Auth(alice), txn.PostConversationRead{Host: site.host, ID: encodeConversationID(amyURL)})
		require.NoError(t, err)
	})

	t.Run("removing a conversation removes the caller's messages from that person, and no one else's", func(t *testing.T) {
		site.directMessage(t, bob, amyURL, amyNote, "amy also wrote to bob", 100)

		_, err := DeleteConversation(site.server)(m1Auth(alice), txn.DeleteConversation{Host: site.host, ID: encodeConversationID(amyURL)})
		require.NoError(t, err)

		messages, err := conversationMessages(site.factory, session, m1Auth(alice), encodeConversationID(amyURL))
		require.NoError(t, err)
		require.Empty(t, messages)

		messages, err = conversationMessages(site.factory, session, m1Auth(bob), encodeConversationID(amyURL))
		require.NoError(t, err)
		require.Len(t, messages, 1)

		// The sent reply is not a notification, so the conversation is still listed from it
		conversations, _, err := list(m1Auth(alice), txn.GetConversations{Host: site.host})
		require.NoError(t, err)
		require.Len(t, conversations, 3)
		require.Equal(t, "<p>older reply to amy</p>", conversations[2].LastStatus.Content)

		// Removing it again, or removing one that never existed, counts as done
		for _, id := range []string{encodeConversationID(amyURL), encodeConversationID("https://nobody.example/users/x")} {
			_, err = DeleteConversation(site.server)(m1Auth(alice), txn.DeleteConversation{Host: site.host, ID: id})
			require.NoError(t, err)
		}
	})

	t.Run("an ID that is not a conversation ID is a bad request", func(t *testing.T) {
		for _, id := range []string{"", "c_", "12345", amyNew.NotificationID.Hex(), "u_aHR0cHM6Ly9leGFtcGxl", "c_!!!", amyURL} {
			_, err := DeleteConversation(site.server)(m1Auth(alice), txn.DeleteConversation{Host: site.host, ID: id})
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), "%q", id)
			m1RequireFailure(t, err, "Unrecognized conversation")

			_, err = PostConversationRead(site.server)(m1Auth(alice), txn.PostConversationRead{Host: site.host, ID: id})
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), "%q", id)
			m1RequireFailure(t, err, "Finding conversation")
		}
	})

	t.Run("a caller who is not a User cannot list conversations", func(t *testing.T) {
		conversations, _, err := list(model.Authorization{UserID: primitive.NewObjectID()}, txn.GetConversations{Host: site.host})
		m1RequireFailure(t, err, "Loading user")
		require.Equal(t, []object.Conversation{}, conversations)
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		conversations, _, err := list(m1Auth(alice), txn.GetConversations{Host: "unknown.example"})
		m1RequireFailure(t, err, "Unrecognized Domain")
		require.Equal(t, []object.Conversation{}, conversations, "the list is empty, never nil")

		_, err = DeleteConversation(site.server)(m1Auth(alice), txn.DeleteConversation{Host: "unknown.example", ID: encodeConversationID(amyURL)})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, err = PostConversationRead(site.server)(m1Auth(alice), txn.PostConversationRead{Host: "unknown.example", ID: encodeConversationID(amyURL)})
		m1RequireFailure(t, err, "Unrecognized Domain")
	})

	t.Run("a closed database fails every endpoint", func(t *testing.T) {
		closed := m1ClosedSite(t)

		_, _, err := GetConversations(closed.server)(m1Auth(alice), txn.GetConversations{Host: closed.host})
		m1RequireFailure(t, err, "Querying direct messages")

		_, err = DeleteConversation(closed.server)(m1Auth(alice), txn.DeleteConversation{Host: closed.host, ID: encodeConversationID(amyURL)})
		m1RequireFailure(t, err, "Finding conversation")

		_, err = PostConversationRead(closed.server)(m1Auth(alice), txn.PostConversationRead{Host: closed.host, ID: encodeConversationID(amyURL)})
		m1RequireFailure(t, err, "Finding conversation")
	})
}

// FuzzConversationID confirms every non-empty address survives the round trip, and nothing else decodes to one
func FuzzConversationID(f *testing.F) {

	for _, seed := range []string{"https://mastodon.social/ap/users/117111409165181205", "", "c_", "c_!!not-base64!!", "\xff\xfe", "c_aGk", "c_aGk=", "u_aGk"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {

		// Encoding then decoding gives the value back, except for the empty address
		decoded, ok := decodeConversationID(encodeConversationID(value))
		require.Equal(t, value != "", ok)
		require.Equal(t, value, decoded)

		// Decoding arbitrary text never panics, and a success is never the empty address
		if address, ok := decodeConversationID(value); ok {
			require.NotEmpty(t, address)
			require.True(t, strings.HasPrefix(value, conversationIDPrefix))
		}
	})
}

// FuzzGroupConversations confirms the groups never exceed the limit and each sender appears once
func FuzzGroupConversations(f *testing.F) {

	f.Add("a,b,a,,c", 2)
	f.Add("", 0)
	f.Add("a,a,a", -1)
	f.Add("x,y,z", 100)

	f.Fuzz(func(t *testing.T, senders string, limit int) {

		messages := []model.Notification{}
		sentMessages := []sentMessage{}

		for index, sender := range strings.Split(senders, ",") {
			messages = append(messages, message(sender, "text", int64(1000-index), index%2 == 0))
			sentMessages = append(sentMessages, sent(sender+"!", "reply", int64(index)))
		}

		groups := addSentMessages(groupConversations(messages, limit), sentMessages, limit)
		require.LessOrEqual(t, len(groups), max(limit, 0))

		seen := map[string]bool{}

		for index, group := range groups {
			require.False(t, seen[group.ActorURL], "one conversation per person")
			seen[group.ActorURL] = true

			if index > 0 {
				require.GreaterOrEqual(t, groups[index-1].latestDate(), group.latestDate(), "newest first")
			}
		}
	})
}

// TestConversationRecipients leaves out the author, unless the message is a note to themselves
func TestConversationRecipients(t *testing.T) {

	const me = "https://local.example/@me"
	const ann = "https://remote.example/@ann"

	// A message to Ann is a conversation with Ann alone
	message := model.NewObject()
	message.Permissions = []string{ann, me, ""}
	require.Equal(t, []string{ann}, conversationRecipients(message, me))

	// A note to yourself keeps you
	message.Permissions = []string{me}
	require.Equal(t, []string{me}, conversationRecipients(message, me))
}
