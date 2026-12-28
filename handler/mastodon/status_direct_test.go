package mastodon

import (
	"net/http"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// mentionTag returns a resolved @mention of the provided actor
func mentionTag(actorURL string) model.Tag {
	return model.Tag{Type: vocab.LinkTypeMention, Name: "@someone", Href: actorURL}
}

// TestCollectDirectRecipients_MentionsAndReplyAuthor confirms every mentioned actor and the
// replied-to author are addressed, once each and in order
func TestCollectDirectRecipients_MentionsAndReplyAuthor(t *testing.T) {

	mentions := model.TagList{mentionTag("https://a.example/@alice"), mentionTag("https://b.example/@bob")}

	result := collectDirectRecipients(mentions, "https://c.example/@carol", "https://me.example/@me")

	require.Equal(t, []string{"https://a.example/@alice", "https://b.example/@bob", "https://c.example/@carol"}, result)
}

// TestCollectDirectRecipients_ReplyAuthorAlreadyMentioned confirms an author who is also
// mentioned is addressed only once
func TestCollectDirectRecipients_ReplyAuthorAlreadyMentioned(t *testing.T) {

	mentions := model.TagList{mentionTag("https://a.example/@alice"), mentionTag("https://a.example/@alice")}

	result := collectDirectRecipients(mentions, "https://a.example/@alice", "https://me.example/@me")

	require.Equal(t, []string{"https://a.example/@alice"}, result)
}

// TestCollectDirectRecipients_NeverTheSender confirms the sender is never one of the recipients,
// even when mentioning themselves or replying to their own post
func TestCollectDirectRecipients_NeverTheSender(t *testing.T) {

	const me = "https://me.example/@me"

	result := collectDirectRecipients(model.TagList{mentionTag(me)}, me, me)

	require.Empty(t, result)
}

// TestCollectDirectRecipients_NoReply confirms a message that is not a reply is addressed to its
// mentions alone
func TestCollectDirectRecipients_NoReply(t *testing.T) {

	result := collectDirectRecipients(model.TagList{mentionTag("https://a.example/@alice")}, "", "https://me.example/@me")

	require.Equal(t, []string{"https://a.example/@alice"}, result)
}

// TestNewDirectActivity_AddressesOnlyRecipients confirms the note and its activity go to the
// recipients alone, never to Public or a followers collection
func TestNewDirectActivity_AddressesOnlyRecipients(t *testing.T) {

	recipients := []string{"https://a.example/@alice", "https://b.example/@bob"}
	mentions := model.TagList{mentionTag("https://a.example/@alice")}

	activity := newDirectActivity("https://me.example", "https://me.example/@me", "<p>hi</p>", "", "https://b.example/@bob/1", mentions, recipients)

	require.Equal(t, vocab.ActivityTypeCreate, activity.Type())
	require.Equal(t, "https://me.example/@me", activity.ActorID())
	require.False(t, activity.IsPublic())
	require.ElementsMatch(t, recipients, activity.Recipients())

	note := activity.Object()
	require.Equal(t, vocab.ObjectTypeNote, note.Type())
	require.False(t, note.IsPublic())
	require.ElementsMatch(t, recipients, note.Recipients())
	require.Equal(t, "https://b.example/@bob/1", note.InReplyTo().ID())
	require.Equal(t, "<p>hi</p>", note.Content())
	require.Equal(t, "", note.Summary())
}

// TestNewDirectActivity_ContentWarning confirms spoiler text becomes Mastodon's content warning
func TestNewDirectActivity_ContentWarning(t *testing.T) {

	activity := newDirectActivity("https://me.example", "https://me.example/@me", "<p>hi</p>", "spoilers", "", nil, []string{"https://a.example/@alice"})

	note := activity.Object()
	require.Equal(t, "spoilers", note.Summary())
	require.True(t, note.Get(propertySensitive).Bool())
	require.True(t, note.InReplyTo().IsNil())
}

// TestNewDirectActivity_StatusIsDirect confirms a Mastodon client reads the note back as a direct message
func TestNewDirectActivity_StatusIsDirect(t *testing.T) {

	activity := newDirectActivity("https://me.example", "https://me.example/@me", "<p>hi</p>", "", "", nil, []string{"https://a.example/@alice"})

	require.Equal(t, "direct", documentVisibility(activity.Object()))
}

// TestNewDirectActivity_LinksMentions confirms each @mention in the text becomes a link to its actor
func TestNewDirectActivity_LinksMentions(t *testing.T) {

	alice := model.Tag{Type: vocab.LinkTypeMention, Name: "alice@a.example", Href: "https://a.example/@alice"}

	activity := newDirectActivity("https://me.example", "https://me.example/@me", "<p>@alice@a.example hi</p>", "", "", model.TagList{alice}, []string{"https://a.example/@alice"})

	content := activity.Object().Content()
	require.Contains(t, content, `href="https://a.example/@alice"`)
	require.Contains(t, content, "hi")
}

// TestCollectDirectRecipients_OddInputs confirms blanks and repeats never become recipients
func TestCollectDirectRecipients_OddInputs(t *testing.T) {

	require.Equal(t, []string{}, collectDirectRecipients(nil, "", ""), "nobody at all gives an empty, non-nil list")
	require.Equal(t, []string{}, collectDirectRecipients(model.TagList{mentionTag("")}, "", "https://me.example/@me"))

	mentions := model.TagList{mentionTag("https://a.example/@amy"), mentionTag("https://a.example/@amy"), mentionTag(""), mentionTag("https://A.example/@amy")}
	require.Equal(t,
		[]string{"https://a.example/@amy", "https://A.example/@amy", "https://b.example/@bo"},
		collectDirectRecipients(mentions, "https://b.example/@bo", ""),
		"addresses are compared exactly, so a different letter case is a second recipient")

	// An empty sender rules nothing out beyond the blank address
	require.Equal(t, []string{"https://b.example/@bo"}, collectDirectRecipients(nil, "https://b.example/@bo", ""))
}

// TestNewDirectActivity_Minimal confirms the smallest note has no reply, no warning, and empty lists
func TestNewDirectActivity_Minimal(t *testing.T) {

	activity := newDirectActivity("https://me.example", "https://me.example/@me", "", "", "", nil, nil)

	require.Equal(t, vocab.ActivityTypeCreate, activity.Type())
	require.Equal(t, "https://me.example/@me", activity.ActorID())
	require.False(t, activity.IsPublic())

	note := activity.Object()
	require.Equal(t, vocab.ObjectTypeNote, note.Type())
	require.Equal(t, "https://me.example/@me", note.AttributedTo().ID())
	require.Empty(t, note.Content())
	require.Empty(t, note.InReplyTo().ID())
	require.Empty(t, note.Summary())
	require.False(t, note.Get(propertySensitive).Bool())
	require.Empty(t, note.Recipients())
	require.False(t, note.Published().IsZero())

	// The lists are empty arrays, never null, so that a strict reader can decode them
	value := note.Map()
	require.Equal(t, []any{}, value[vocab.PropertyTo])
	require.Equal(t, []any{}, value[vocab.PropertyTag])
}

// TestNewDirectActivity_ReplyAndRecipients confirms the reply address and every recipient reach both layers
func TestNewDirectActivity_ReplyAndRecipients(t *testing.T) {

	recipients := []string{"https://a.example/@amy", "https://b.example/@bo"}
	activity := newDirectActivity("https://me.example", "https://me.example/@me", "<p>hi</p>", "", "https://a.example/notes/1", nil, recipients)

	require.Equal(t, "https://a.example/notes/1", activity.Object().InReplyTo().ID())
	require.ElementsMatch(t, recipients, activity.Recipients())
	require.ElementsMatch(t, recipients, activity.Object().Recipients())
	require.Equal(t, "<p>hi</p>", activity.Object().Content())
}

// TestDirectStatus covers the direct-message helpers that read the database and the remote server
func TestDirectStatus(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	amyURL := remote.actor("amy")
	boURL := remote.actor("bo")
	remoteHost := strings.TrimPrefix(remote.server.URL, "http://")
	remote.putJSON("/.well-known/webfinger", `{"subject":"acct:amy@`+remoteHost+`","links":[{"rel":"self","type":"application/activity+json","href":"`+amyURL+`"}]}`)

	amyNote := remote.note("/notes/1", amyURL, "<p>from amy</p>", nil)
	boActivity := remote.put("/activities/2", map[string]any{"type": "Announce", "actor": boURL})
	authorless := remote.put("/notes/3", map[string]any{"type": "Note", "content": "<p>nobody</p>"})

	t.Run("replyAuthorURL reads the author from the post, then from its actor", func(t *testing.T) {
		require.Empty(t, replyAuthorURL(site.factory, session, m1Auth(alice), ""), "no post, no author")
		require.Equal(t, amyURL, replyAuthorURL(site.factory, session, m1Auth(alice), amyNote))
		require.Equal(t, boURL, replyAuthorURL(site.factory, session, m1Auth(alice), boActivity))
	})

	t.Run("replyAuthorURL falls back to the sender of the caller's own notification", func(t *testing.T) {
		unreadable := "http://127.0.0.1:1/notes/private"
		require.Empty(t, replyAuthorURL(site.factory, session, m1Auth(alice), unreadable), "nothing is known about the post")

		site.directMessage(t, alice, "http://127.0.0.1:1/users/sender", unreadable, "a private note", 1000)
		require.Equal(t, "http://127.0.0.1:1/users/sender", replyAuthorURL(site.factory, session, m1Auth(alice), unreadable))
		require.Empty(t, replyAuthorURL(site.factory, session, m1Auth(bob), unreadable), "another User's notification is not used")

		// A post that loads but names no author also falls back to the notification
		require.Empty(t, replyAuthorURL(site.factory, session, m1Auth(alice), authorless))
		site.directMessage(t, alice, amyURL, authorless, "who wrote this", 2000)
		require.Equal(t, amyURL, replyAuthorURL(site.factory, session, m1Auth(alice), authorless))
	})

	t.Run("directRecipients resolves full handles, and adds the author of the post replied to", func(t *testing.T) {
		mentions, recipients := directRecipients(site.factory, session, m1Auth(alice), &alice, "Hello @amy@"+remoteHost+" and @bob and @nobody@127.0.0.1:1", "")
		require.Len(t, mentions, 1, "a bare local name and an unreachable handle resolve to nobody")
		require.Equal(t, "amy@"+remoteHost, mentions[0].Name)
		require.Equal(t, amyURL, mentions[0].Href)
		require.Equal(t, []string{amyURL}, recipients)

		mentions, recipients = directRecipients(site.factory, session, m1Auth(alice), &alice, "no mentions here", boActivity)
		require.Empty(t, mentions)
		require.Equal(t, []string{boURL}, recipients)

		mentions, recipients = directRecipients(site.factory, session, m1Auth(alice), &alice, "", "")
		require.Empty(t, mentions)
		require.Equal(t, []string{}, recipients)
	})

	t.Run("a direct message with media is refused before anything else", func(t *testing.T) {
		status, err := postDirectStatus(site.factory, session, m1Auth(alice), &alice, txn.PostStatus{Status: "@amy@" + remoteHost, MediaIDs: []string{"1"}})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
		require.Equal(t, "Media in direct messages is not supported yet", derp.Message(err))
		require.Equal(t, object.Status{}, status)
	})

	t.Run("a direct message to nobody is refused", func(t *testing.T) {
		for _, text := range []string{"", "no mentions", "@bob", "@nobody@127.0.0.1:1"} {
			_, err := postDirectStatus(site.factory, session, m1Auth(alice), &alice, txn.PostStatus{Status: text})
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), text)
			require.Equal(t, "A direct message needs at least one @mention", derp.Message(err))
		}

		// A reply to the caller's own post has only the sender to address
		_, own := site.post(t, alice, "My own post", "")
		_, err := postDirectStatus(site.factory, session, m1Auth(alice), &alice, txn.PostStatus{Status: "talking to myself", InReplyToID: own.StreamID.Hex()})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	})

	t.Run("a direct message is saved for its recipients only, and answered as a direct status", func(t *testing.T) {
		status, err := PostStatus(site.server)(m1Auth(alice), txn.PostStatus{
			Host:        site.host,
			Status:      "A secret for @amy@" + remoteHost,
			Visibility:  "direct",
			SpoilerText: "private",
			InReplyToID: model.EncodeRemoteStatusID(boActivity),
		})
		require.NoError(t, err, m1ErrorText(err))

		require.Equal(t, "direct", status.Visibility)
		require.Equal(t, alice.UserID.Hex(), status.Account.ID)
		require.Equal(t, "private", status.SpoilerText)
		require.True(t, status.Sensitive)
		require.Contains(t, status.Content, `href="`+amyURL+`"`, "the mention is linked to its actor")
		require.Len(t, status.Mentions, 1)
		require.Equal(t, amyURL, status.Mentions[0].URL)
		require.True(t, strings.HasPrefix(status.URI, site.factory.Host()+"/@"+alice.UserID.Hex()+"/pub/objects/"))
		require.Equal(t, model.EncodeRemoteStatusID(status.URI), status.ID)

		// No Stream was published, and the saved note is readable only by the two recipients
		count, _, err := site.factory.Stream().SummarizeByUser(session, model.Authorization{}, alice.UserID)
		require.NoError(t, err)
		require.EqualValues(t, 1, count, "only the public post from the earlier case")

		sentMessages, err := sentDirectMessages(site.factory, session, alice.UserID)
		require.NoError(t, err)
		require.Len(t, sentMessages, 2)
		require.ElementsMatch(t, []string{amyURL, boURL}, []string{sentMessages[0].RecipientURL, sentMessages[1].RecipientURL})
		require.Equal(t, boActivity, sentMessages[0].Note.GetString(vocab.PropertyInReplyTo))
	})

	t.Run("a failing database fails the save", func(t *testing.T) {
		_, err := postDirectStatus(site.factory, site.deadSession(t), m1Auth(alice), &alice, txn.PostStatus{Status: "Hello @amy@" + remoteHost})
		m1RequireFailure(t, err, "Creating direct message")
	})
}

// FuzzCollectDirectRecipients confirms the list never holds the sender, a blank, or a repeat
func FuzzCollectDirectRecipients(f *testing.F) {

	f.Add("https://a.example/@amy,https://b.example/@bo", "https://c.example/@cy", "https://me.example/@me")
	f.Add("", "", "")
	f.Add("x,x,,x", "x", "x")
	f.Add("\xff,me", "me", "me")

	f.Fuzz(func(t *testing.T, mentioned string, replyAuthor string, sender string) {

		mentions := model.TagList{}

		for _, actorURL := range strings.Split(mentioned, ",") {
			mentions = append(mentions, mentionTag(actorURL))
		}

		recipients := collectDirectRecipients(mentions, replyAuthor, sender)
		require.NotNil(t, recipients)

		seen := map[string]bool{}

		for _, recipient := range recipients {
			require.NotEmpty(t, recipient)
			require.NotEqual(t, sender, recipient)
			require.False(t, seen[recipient])
			seen[recipient] = true
		}

		if replyAuthor != "" && replyAuthor != sender {
			require.Contains(t, recipients, replyAuthor, "a reply always reaches the author it answers")
		}
	})
}

// FuzzNewDirectActivity confirms any text builds a private note addressed to exactly its recipients
func FuzzNewDirectActivity(f *testing.F) {

	f.Add("<p>hi @amy@a.example</p>", "warning", "https://a.example/notes/1", "https://a.example/@amy")
	f.Add("", "", "", "")
	f.Add("<script>alert(1)</script>", "\xff", "not a url", "https://www.w3.org/ns/activitystreams#Public")

	f.Fuzz(func(t *testing.T, content string, spoiler string, inReplyTo string, recipient string) {

		// RULE: the public address is never a recipient here, because mentions resolve to actors
		if recipient == vocab.NamespaceActivityStreamsPublic || recipient == "as:Public" || recipient == "Public" {
			t.Skip()
		}

		activity := newDirectActivity("https://me.example", "https://me.example/@me", content, spoiler, inReplyTo, nil, []string{recipient})
		note := activity.Object()

		require.Equal(t, vocab.ActivityTypeCreate, activity.Type())
		require.Equal(t, vocab.ObjectTypeNote, note.Type())
		require.Equal(t, spoiler != "", note.Get(propertySensitive).Bool())
		require.Equal(t, []any{recipient}, note.Map()[vocab.PropertyTo])
	})
}
