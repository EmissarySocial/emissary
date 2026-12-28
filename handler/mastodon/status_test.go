package mastodon

import (
	"net/http"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m0Unreachable is an address on this machine that the client refuses to load, so nothing leaves the test
const m0Unreachable = "http://127.0.0.1:1/notes/unreachable"

// m0Draft inserts an unpublished article by a User, which only its author and editors may view
func (site *m0Site) m0Draft(t *testing.T, author model.User, text string) model.Stream {

	t.Helper()

	stream := model.NewStream()
	stream.TemplateID = "article-markdown"
	stream.ParentID = author.UserID
	stream.AttributedTo = author.PersonLink()
	stream.SocialRole = "Article"
	stream.URL = site.factory.Host() + "/" + stream.StreamID.Hex()
	stream.Label = "A Draft"
	stream.Content = site.factory.Content().New(model.ContentFormatText, text)

	site.insert(t, "Stream", &stream)
	return stream
}

// TestStatus runs the status handlers against one site
func TestStatus(t *testing.T) {

	site := m0NewSite(t)

	t.Run("PostStatus", func(t *testing.T) { m0TestPostStatus(t, site) })
	t.Run("GetStatus", func(t *testing.T) { m0TestGetStatus(t, site) })
	t.Run("Reads", func(t *testing.T) { m0TestStatusReads(t, site) })
	t.Run("Writes", func(t *testing.T) { m0TestStatusWrites(t, site) })
	t.Run("Mutes", func(t *testing.T) { m0TestStatusMutes(t, site) })
	t.Run("Reactions", func(t *testing.T) { m0TestStatusReactions(t, site) })
}

// m0TestPostStatus covers creating a status
func m0TestPostStatus(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	handler := PostStatus(site.server)

	alice, aliceAuth := site.user(t, "postalice")
	_, bobAuth := site.user(t, "postbob")

	t.Run("a host this server does not serve", func(t *testing.T) {
		status, err := handler(aliceAuth, txn.PostStatus{Host: m0UnknownHost, Status: "x"})
		m0RequireMisdirected(t, err)
		require.Equal(t, object.Status{}, status)
	})

	t.Run("a failing database", func(t *testing.T) {
		_, err := PostStatus(broken.server)(aliceAuth, txn.PostStatus{Host: broken.host, Status: "x"})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Loading user", derp.Message(err))
	})

	t.Run("a caller who is not a User here", func(t *testing.T) {
		_, err := handler(model.Authorization{}, txn.PostStatus{Host: site.host, Status: "x"})
		require.True(t, derp.IsNotFound(err))

		_, err = handler(model.Authorization{UserID: primitive.NewObjectID()}, txn.PostStatus{Host: site.host, Status: "x"})
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, "Loading user", derp.Message(err))
	})

	t.Run("a scheduled time of only spaces is not a schedule", func(t *testing.T) {
		status, err := handler(aliceAuth, txn.PostStatus{Host: site.host, Status: "now", ScheduledAt: " \t\n"})
		require.NoError(t, err)
		require.Equal(t, "<p>now</p>", status.Content)
	})

	t.Run("a scheduled time or a poll is refused before the host is looked up", func(t *testing.T) {
		_, err := handler(aliceAuth, txn.PostStatus{Host: m0UnknownHost, ScheduledAt: "2030-01-01T00:00:00Z"})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))

		poll := txn.PostStatus{Host: m0UnknownHost}
		poll.Poll.Options = []string{""}
		_, err = handler(aliceAuth, poll)
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	})

	t.Run("visibility", func(t *testing.T) {

		for _, visibility := range []string{"", "public"} {
			status, err := handler(aliceAuth, txn.PostStatus{Host: site.host, Status: "visible", Visibility: visibility})
			require.NoError(t, err, "%q", visibility)
			require.Equal(t, "public", status.Visibility)
		}

		for _, visibility := range []string{"unlisted", "private", "PUBLIC", " public", "followers", "\x00"} {
			status, err := handler(aliceAuth, txn.PostStatus{Host: site.host, Status: "hidden", Visibility: visibility})
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), "%q", visibility)
			require.Equal(t, object.Status{}, status)
		}

		// A direct message that mentions nobody has nobody to go to
		_, err := handler(aliceAuth, txn.PostStatus{Host: site.host, Status: "to nobody", Visibility: "direct"})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	})

	t.Run("every part of a new status", func(t *testing.T) {

		status, err := handler(aliceAuth, txn.PostStatus{
			Host:        site.host,
			Status:      "Hello <b>world</b> & #Golang\n\nSecond paragraph ☃",
			SpoilerText: "A warning",
			Sensitive:   false,
			Language:    "en",
		})
		require.NoError(t, err)

		stream := site.stream(t, status.ID)

		require.Equal(t, stream.URL, status.URI)
		require.Equal(t, site.factory.Host()+"/"+status.ID, status.URL)
		require.Equal(t, "A warning", status.SpoilerText)
		require.True(t, status.Sensitive, "a content warning makes the post sensitive, whatever the client sent")
		require.Equal(t, "public", status.Visibility)
		require.Equal(t, alice.UserID.Hex(), status.Account.ID)
		require.Equal(t, "", status.InReplyToID)
		require.Equal(t, "", status.EditedAt)
		require.Empty(t, status.MediaAttachments)
		require.Empty(t, status.Mentions)
		require.Equal(t, []object.StatusTag{{Name: "Golang", URL: site.factory.Host() + "/tags/Golang"}}, []object.StatusTag(status.Tags))

		// The text is escaped and split into paragraphs. This Template has no page to link a hashtag to.
		require.Equal(t, `<p>Hello &lt;b&gt;world&lt;/b&gt; &amp; #Golang</p><p>Second paragraph ☃</p>`, status.Content)

		// The Stream belongs to the token's User, in their outbox
		require.Equal(t, alice.UserID, stream.ParentID)
		require.Equal(t, alice.UserID, stream.AttributedTo.UserID)
		require.Equal(t, "outbox-message", stream.TemplateID)
		require.Equal(t, "Note", stream.SocialRole)
		require.True(t, stream.IsPublished())
		require.Equal(t, model.ContentFormatText, stream.Content.Format)
		require.Equal(t, "Hello <b>world</b> & #Golang\n\nSecond paragraph ☃", stream.Content.Raw)
	})

	t.Run("an empty status is published", func(t *testing.T) {
		status, err := handler(aliceAuth, txn.PostStatus{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, "", status.Content)
	})

	t.Run("a status may fill the advertised limit, and no more", func(t *testing.T) {
		longest := strings.Repeat("x", instanceMaxCharacters)
		_, err := handler(aliceAuth, txn.PostStatus{Host: site.host, Status: longest})
		require.NoError(t, err)

		status, err := handler(aliceAuth, txn.PostStatus{Host: site.host, Status: longest + "x"})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, object.Status{}, status)
	})

	t.Run("media that cannot be attached stops the post", func(t *testing.T) {
		for _, mediaID := range []string{"garbage", "", primitive.NewObjectID().Hex()} {
			status, err := handler(aliceAuth, txn.PostStatus{Host: site.host, Status: "with media", MediaIDs: []string{mediaID}})
			require.Error(t, err, "%q", mediaID)
			require.Equal(t, "Attaching media", derp.Message(err))
			require.Equal(t, object.Status{}, status)
		}
	})

	t.Run("a reply names the post and its author", func(t *testing.T) {
		parent := site.post(t, aliceAuth, "the parent")
		site.cacheStatus(t, parent)

		reply, err := handler(bobAuth, txn.PostStatus{Host: site.host, Status: "the reply", InReplyToID: parent.ID})
		require.NoError(t, err)
		require.Equal(t, parent.ID, reply.InReplyToID)
		require.Equal(t, alice.UserID.Hex(), reply.InReplyToAccountID)
		require.Equal(t, parent.URI, site.stream(t, reply.ID).InReplyTo)
	})

	t.Run("a reply to something that is not a status ID", func(t *testing.T) {
		// The ID is used as the parent's address, which cannot be loaded, so nothing is published
		status, err := handler(bobAuth, txn.PostStatus{Host: site.host, Status: "to nothing", InReplyToID: "not a status"})
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, "Publishing stream", derp.Message(err))
		require.Equal(t, object.Status{}, status)
	})
}

// m0TestGetStatus covers reading one status by each kind of ID
func m0TestGetStatus(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	handler := GetStatus(site.server)

	alice, aliceAuth := site.user(t, "getalice")
	_, bobAuth := site.user(t, "getbob")

	post := site.post(t, aliceAuth, "a public post")
	draft := site.m0Draft(t, alice, "secret words")

	ada := site.actor(t, "getada")
	note := site.note(t, "get", ada, "<p>from afar</p>", nil)
	inFeed := site.newsItem(t, alice.UserID, note, ada, 7001, nil)

	t.Run("a Stream's ID", func(t *testing.T) {

		for name, auth := range map[string]model.Authorization{"the author": aliceAuth, "another User": bobAuth, "an anonymous caller": {}} {
			status, err := handler(auth, txn.GetStatus{Host: site.host, ID: post.ID})
			require.NoError(t, err, name)
			require.Equal(t, post.ID, status.ID, name)
			require.Equal(t, "<p>a public post</p>", status.Content, name)
			require.Equal(t, alice.UserID.Hex(), status.Account.ID, name)
		}
	})

	t.Run("a draft is shown to its author alone", func(t *testing.T) {
		status, err := handler(aliceAuth, txn.GetStatus{Host: site.host, ID: draft.StreamID.Hex()})
		require.NoError(t, err)
		require.Equal(t, draft.StreamID.Hex(), status.ID)
		require.NotNil(t, status.Card, "an article is shown as a link card")

		status, err = handler(bobAuth, txn.GetStatus{Host: site.host, ID: draft.StreamID.Hex()})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, object.Status{}, status)

		// An anonymous caller is not told that the draft exists
		status, err = handler(model.Authorization{}, txn.GetStatus{Host: site.host, ID: draft.StreamID.Hex()})
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, object.Status{}, status)

		// A domain owner may read anything
		owner := model.Authorization{UserID: bobAuth.UserID, DomainOwner: true}
		_, err = handler(owner, txn.GetStatus{Host: site.host, ID: draft.StreamID.Hex()})
		require.NoError(t, err)
	})

	t.Run("an ID that names nothing", func(t *testing.T) {
		_, err := handler(aliceAuth, txn.GetStatus{Host: site.host, ID: primitive.NewObjectID().Hex()})
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, "Loading stream", derp.Message(err))
	})

	t.Run("a host this server does not serve, and a failing database", func(t *testing.T) {
		_, err := handler(aliceAuth, txn.GetStatus{Host: m0UnknownHost, ID: post.ID})
		m0RequireMisdirected(t, err)

		_, err = handler(aliceAuth, txn.GetStatus{Host: m0UnknownHost, ID: model.EncodeRemoteStatusID(note)})
		m0RequireMisdirected(t, err)

		_, err = GetStatus(broken.server)(aliceAuth, txn.GetStatus{Host: broken.host, ID: post.ID})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})

	t.Run("a NewsItem's ID, for its owner alone", func(t *testing.T) {
		status, err := handler(aliceAuth, txn.GetStatus{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.Equal(t, inFeed.NewsItemID.Hex(), status.ID)
		require.Equal(t, note, status.URI)
		require.Equal(t, "<p>from afar</p>", status.Content)
		require.Equal(t, model.EncodeRemoteAccountID(ada), status.Account.ID)

		// The ID that the home timeline gives a boost of the post finds it too
		boosted, err := handler(aliceAuth, txn.GetStatus{Host: site.host, ID: "b" + inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.Equal(t, status, boosted)

		_, err = handler(bobAuth, txn.GetStatus{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.True(t, derp.IsNotFound(err), "another User's feed item is not found, as a Stream or anything else")
	})

	t.Run("an encoded address of a post on another server", func(t *testing.T) {
		status, err := handler(bobAuth, txn.GetStatus{Host: site.host, ID: model.EncodeRemoteStatusID(note)})
		require.NoError(t, err)
		require.Equal(t, model.EncodeRemoteStatusID(note), status.ID)
		require.Equal(t, note, status.URI)
		require.Equal(t, "<p>from afar</p>", status.Content)
		require.Equal(t, "2021-06-07T08:09:10.000Z", status.CreatedAt)
		require.Equal(t, "public", status.Visibility)
		require.Equal(t, model.EncodeRemoteAccountID(ada), status.Account.ID)
		require.Equal(t, "getada", status.Account.Username)
		require.False(t, status.Favourited)
		require.False(t, status.Reblogged)
		require.False(t, status.Bookmarked)
	})

	t.Run("an encoded address that cannot be read", func(t *testing.T) {
		status, err := handler(bobAuth, txn.GetStatus{Host: site.host, ID: model.EncodeRemoteStatusID(m0Unreachable)})
		require.Error(t, err)
		require.Equal(t, "Loading post", derp.Message(err))
		require.Equal(t, object.Status{}, status)
	})

	t.Run("a Stream's address finds its own domain, whatever host the request named", func(t *testing.T) {
		status, err := handler(bobAuth, txn.GetStatus{Host: m0UnknownHost, ID: post.URI})
		require.NoError(t, err)
		require.Equal(t, post.ID, status.ID)

		_, err = handler(bobAuth, txn.GetStatus{Host: site.host, ID: draft.URL})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))

		_, err = handler(aliceAuth, txn.GetStatus{Host: site.host, ID: draft.URL})
		require.NoError(t, err)

		_, err = handler(bobAuth, txn.GetStatus{Host: site.host, ID: site.factory.Host() + "/" + primitive.NewObjectID().Hex()})
		require.True(t, derp.IsNotFound(err))
	})

	t.Run("anything else is read as an address on a domain that is not served", func(t *testing.T) {

		for _, id := range []string{"", "garbage", "p_", "p_!!!", post.ID + "0", "https://" + m0UnknownHost + "/" + post.ID, "/" + post.ID} {
			status, err := handler(aliceAuth, txn.GetStatus{Host: site.host, ID: id})
			m0RequireMisdirected(t, err)
			require.Equal(t, "Loading stream", derp.Message(err), "%q", id)
			require.Equal(t, object.Status{}, status)
		}

		// An ID that is not even an address is a server error
		_, err := handler(aliceAuth, txn.GetStatus{Host: site.host, ID: "\x00"})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})
}

// m0TestStatusReads covers the source, history and translation of a status, and the helpers that find one
func m0TestStatusReads(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)

	alice, aliceAuth := site.user(t, "readalice")
	_, bobAuth := site.user(t, "readbob")

	posted, err := PostStatus(site.server)(aliceAuth, txn.PostStatus{Host: site.host, Status: "plain *source* text", SpoilerText: "careful"})
	require.NoError(t, err)

	draft := site.m0Draft(t, alice, "secret words")

	ada := site.actor(t, "readada")
	note := site.note(t, "read", ada, "<p>from afar</p>", nil)
	inFeed := site.newsItem(t, alice.UserID, note, ada, 7101, nil)

	t.Run("GetStatus_Source", func(t *testing.T) {

		handler := GetStatus_Source(site.server)
		want := object.StatusSource{ID: posted.ID, Text: "plain *source* text", SpoilerText: "careful"}

		for name, auth := range map[string]model.Authorization{"the author": aliceAuth, "another User": bobAuth, "an anonymous caller": {}} {
			source, err := handler(auth, txn.GetStatus_Source{Host: site.host, ID: posted.ID})
			require.NoError(t, err, name)
			require.Equal(t, want, source, name)
		}

		// The Stream's address names it too, and the answer still includes the ID
		source, err := handler(bobAuth, txn.GetStatus_Source{Host: site.host, ID: posted.URI})
		require.NoError(t, err)
		require.Equal(t, want, source)

		// A draft's source is for its author alone
		source, err = handler(aliceAuth, txn.GetStatus_Source{Host: site.host, ID: draft.StreamID.Hex()})
		require.NoError(t, err)
		require.Equal(t, object.StatusSource{ID: draft.StreamID.Hex(), Text: "secret words"}, source)

		source, err = handler(bobAuth, txn.GetStatus_Source{Host: site.host, ID: draft.StreamID.Hex()})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, object.StatusSource{}, source)

		// Only a Stream has a source
		for _, id := range []string{"garbage", primitive.NewObjectID().Hex(), inFeed.NewsItemID.Hex(), model.EncodeRemoteStatusID(note), note} {
			_, err := handler(aliceAuth, txn.GetStatus_Source{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
		}

		_, err = handler(aliceAuth, txn.GetStatus_Source{Host: site.host, ID: ""})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))

		// The same path on another host does not name the Stream
		_, err = handler(bobAuth, txn.GetStatus_Source{Host: site.host, ID: "https://other.test/" + posted.ID})
		require.Error(t, err)
		require.Equal(t, "Loading stream", derp.Message(err))

		_, err = handler(aliceAuth, txn.GetStatus_Source{Host: m0UnknownHost, ID: posted.ID})
		m0RequireMisdirected(t, err)

		_, err = GetStatus_Source(broken.server)(aliceAuth, txn.GetStatus_Source{Host: broken.host, ID: posted.ID})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})

	t.Run("GetStatus_History", func(t *testing.T) {

		handler := GetStatus_History(site.server)

		history, err := handler(bobAuth, txn.GetStatus_History{Host: site.host, ID: posted.ID})
		require.NoError(t, err)
		require.Len(t, history, 1, "the current version is the only revision")
		require.Equal(t, posted.Content, history[0].Content)
		require.Equal(t, "careful", history[0].SpoilerText)
		require.True(t, history[0].Sensitive)
		require.Equal(t, posted.CreatedAt, history[0].CreatedAt)
		require.Equal(t, alice.UserID.Hex(), history[0].Account.ID)

		// Every kind of status ID has a history
		history, err = handler(aliceAuth, txn.GetStatus_History{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.Equal(t, "<p>from afar</p>", history[0].Content)

		history, err = handler(bobAuth, txn.GetStatus_History{Host: site.host, ID: model.EncodeRemoteStatusID(note)})
		require.NoError(t, err)
		require.Equal(t, "<p>from afar</p>", history[0].Content)

		// Whatever stops the status from loading stops its history, with the same code
		history, err = handler(bobAuth, txn.GetStatus_History{Host: site.host, ID: draft.StreamID.Hex()})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "Loading status", derp.Message(err))
		require.Nil(t, history)

		_, err = handler(bobAuth, txn.GetStatus_History{Host: site.host, ID: primitive.NewObjectID().Hex()})
		require.True(t, derp.IsNotFound(err))

		_, err = handler(bobAuth, txn.GetStatus_History{Host: m0UnknownHost, ID: posted.ID})
		m0RequireMisdirected(t, err)

		_, err = handler(bobAuth, txn.GetStatus_History{Host: site.host, ID: ""})
		m0RequireMisdirected(t, err)
	})

	t.Run("PostStatus_Translate", func(t *testing.T) {

		handler := PostStatus_Translate(site.server)

		// The status is named by its ID or its address, and this Domain has no vendor to translate it
		for _, id := range []string{posted.ID, posted.URI} {
			translation, err := handler(bobAuth, txn.PostStatus_Translate{Host: site.host, ID: id, Lang: "fr"})
			require.Equal(t, http.StatusForbidden, derp.ErrorCode(err), "%q", id)
			require.Equal(t, "Translating status", derp.Message(err), "%q", id)
			require.Equal(t, object.Translation{}, translation)
		}

		_, err := handler(model.Authorization{}, txn.PostStatus_Translate{Host: site.host, ID: posted.ID})
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))

		_, err = handler(bobAuth, txn.PostStatus_Translate{Host: m0UnknownHost, ID: posted.ID})
		m0RequireMisdirected(t, err)

		_, err = handler(bobAuth, txn.PostStatus_Translate{Host: site.host, ID: ""})
		m0RequireMisdirected(t, err)

		_, err = handler(bobAuth, txn.PostStatus_Translate{Host: site.host, ID: draft.URL})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "Loading status", derp.Message(err), "refused before any translation")

		_, err = handler(bobAuth, txn.PostStatus_Translate{Host: site.host, ID: site.factory.Host() + "/" + primitive.NewObjectID().Hex()})
		require.True(t, derp.IsNotFound(err))

		_, err = PostStatus_Translate(broken.server)(bobAuth, txn.PostStatus_Translate{Host: broken.host, ID: broken.factory.Host() + "/" + posted.ID})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})

	t.Run("resolveStatusURL", func(t *testing.T) {

		session := site.session(t)

		check := func(name string, auth model.Authorization, id string, want string) {
			t.Helper()
			t.Run(name, func(t *testing.T) {
				require.Equal(t, want, resolveStatusURL(site.factory, session, auth, id))
			})
		}

		orphan := primitive.NewObjectID().Hex()

		check("no ID", aliceAuth, "", "")
		check("an encoded address", aliceAuth, model.EncodeRemoteStatusID(note), note)
		check("an encoded address that was never fetched", aliceAuth, model.EncodeRemoteStatusID(m0Unreachable), m0Unreachable)
		check("the caller's own NewsItem", aliceAuth, inFeed.NewsItemID.Hex(), note)
		check("another User's NewsItem is handed back as it came", bobAuth, inFeed.NewsItemID.Hex(), inFeed.NewsItemID.Hex())
		check("a Stream", bobAuth, posted.ID, posted.URI)
		check("a draft Stream, whoever asks", bobAuth, draft.StreamID.Hex(), draft.URL)
		check("an ID that names nothing is handed back", aliceAuth, orphan, orphan)
		check("anything else is assumed to be an address already", aliceAuth, "not a status", "not a status")
		check("a broken encoded address is handed back", aliceAuth, "p_!!!", "p_!!!")
	})

	t.Run("loadStreamByStatusID and reloadedStreamStatus", func(t *testing.T) {

		session := site.session(t)

		byID := model.NewStream()
		require.NoError(t, loadStreamByStatusID(site.factory, session, posted.ID, &byID))
		require.Equal(t, posted.URI, byID.URL)

		byURL := model.NewStream()
		require.NoError(t, loadStreamByStatusID(site.factory, session, posted.URI, &byURL))
		require.Equal(t, byID.StreamID, byURL.StreamID)

		for _, id := range []string{"garbage", primitive.NewObjectID().Hex(), posted.ID + "0"} {
			missing := model.NewStream()
			require.True(t, derp.IsNotFound(loadStreamByStatusID(site.factory, session, id, &missing)), "%q", id)
		}

		empty := model.NewStream()
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(loadStreamByStatusID(site.factory, session, "", &empty)))

		status, err := reloadedStreamStatus(site.factory, session, bobAuth, byID.StreamID, "test.location")
		require.NoError(t, err)
		require.Equal(t, posted.ID, status.ID)

		status, err = reloadedStreamStatus(site.factory, session, bobAuth, primitive.NewObjectID(), "test.location")
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, "Reloading stream", derp.Message(err))
		require.Equal(t, object.Status{}, status)
	})

	t.Run("statusSession", func(t *testing.T) {

		factory, session, cancel, err := statusSession(site.server, strings.ToUpper("www."+site.host)+":443", "test.location")
		require.NoError(t, err)
		require.Same(t, site.factory, factory, "the host is matched without its case, port or www")
		require.NotNil(t, session)
		cancel()

		factory, session, cancel, err = statusSession(site.server, "", "test.location")
		m0RequireMisdirected(t, err)
		require.Equal(t, "Unrecognized Domain", derp.Message(err))
		require.Nil(t, factory)
		require.Nil(t, session)
		require.Nil(t, cancel)
	})

	t.Run("statusForPostURL", func(t *testing.T) {

		session := site.session(t)

		// A post whose author is named only as its actor, and one with no author at all
		byActor := site.note(t, "byactor", "", "<p>by actor</p>", map[string]any{"attributedTo": nil, "actor": ada})
		anonymous := site.note(t, "anonymous", "", "<p>by nobody</p>", map[string]any{"attributedTo": nil})

		status, err := statusForPostURL(site.factory, session, aliceAuth, byActor, "test.location")
		require.NoError(t, err)
		require.Equal(t, model.EncodeRemoteAccountID(ada), status.Account.ID)

		status, err = statusForPostURL(site.factory, session, aliceAuth, anonymous, "test.location")
		require.NoError(t, err)
		require.Equal(t, model.EncodeRemoteAccountID(""), status.Account.ID, "a post with no author gets an account with no address")
		require.Equal(t, "", status.Account.URL)

		// The caller's own reactions are filled in
		site.m0Response(t, aliceAuth.UserID, "Like", note)
		site.m0Response(t, bobAuth.UserID, "Announce", note)

		status, err = statusForPostURL(site.factory, session, aliceAuth, note, "test.location")
		require.NoError(t, err)
		require.True(t, status.Favourited)
		require.False(t, status.Reblogged)

		status, err = statusForPostURL(site.factory, session, bobAuth, note, "test.location")
		require.NoError(t, err)
		require.False(t, status.Favourited)
		require.True(t, status.Reblogged)

		_, err = statusForPostURL(site.factory, session, aliceAuth, "", "test.location")
		require.Error(t, err)
		require.Equal(t, "Loading post", derp.Message(err))
	})
}

// m0TestStatusWrites covers editing, deleting and pinning a status, which are for its author or a domain owner
func m0TestStatusWrites(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)

	alice, aliceAuth := site.user(t, "writealice")
	_, bobAuth := site.user(t, "writebob")
	owner := model.Authorization{UserID: bobAuth.UserID, DomainOwner: true}

	t.Run("PutStatus", func(t *testing.T) {

		handler := PutStatus(site.server)
		post := site.post(t, aliceAuth, "before the edit")

		t.Run("an edit with a poll is refused before the host is looked up", func(t *testing.T) {
			poll := txn.PutStatus{Host: m0UnknownHost, ID: post.ID}
			poll.Poll.Options = []string{"yes", "no"}
			_, err := handler(aliceAuth, poll)
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		})

		t.Run("a host this server does not serve, and a failing database", func(t *testing.T) {
			_, err := handler(aliceAuth, txn.PutStatus{Host: m0UnknownHost, ID: post.ID, Status: "x"})
			m0RequireMisdirected(t, err)

			_, err = PutStatus(broken.server)(aliceAuth, txn.PutStatus{Host: broken.host, ID: post.ID, Status: "x"})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		})

		t.Run("a status that does not exist", func(t *testing.T) {
			for _, id := range []string{"garbage", primitive.NewObjectID().Hex(), "b" + primitive.NewObjectID().Hex()} {
				status, err := handler(aliceAuth, txn.PutStatus{Host: site.host, ID: id, Status: "x"})
				require.True(t, derp.IsNotFound(err), "%q", id)
				require.Equal(t, object.Status{}, status)
			}
		})

		t.Run("another User and an anonymous caller are refused, and nothing changes", func(t *testing.T) {
			for name, auth := range map[string]model.Authorization{"another User": bobAuth, "an anonymous caller": {}} {
				status, err := handler(auth, txn.PutStatus{Host: site.host, ID: post.ID, Status: "defaced"})
				require.Equal(t, http.StatusForbidden, derp.ErrorCode(err), name)
				require.Equal(t, "Editing stream", derp.Message(err), name)
				require.Equal(t, object.Status{}, status, name)
			}

			require.Equal(t, "before the edit", site.stream(t, post.ID).Content.Raw)
		})

		t.Run("media that cannot be attached stops the edit", func(t *testing.T) {
			_, err := handler(aliceAuth, txn.PutStatus{Host: site.host, ID: post.ID, Status: "with media", MediaIDs: []string{"garbage"}})
			require.Error(t, err)
			require.Equal(t, "Updating media", derp.Message(err))
			require.Equal(t, "before the edit", site.stream(t, post.ID).Content.Raw)
		})

		t.Run("the author edits the text and the warning", func(t *testing.T) {
			edited, err := handler(aliceAuth, txn.PutStatus{Host: site.host, ID: post.ID, Status: "after <i>the</i> edit", SpoilerText: "now with a warning"})
			require.NoError(t, err)
			require.Equal(t, post.ID, edited.ID)
			require.Equal(t, "<p>after &lt;i&gt;the&lt;/i&gt; edit</p>", edited.Content)
			require.Equal(t, "now with a warning", edited.SpoilerText)
			require.True(t, edited.Sensitive)
			require.NotEmpty(t, edited.EditedAt)
			require.Equal(t, alice.UserID.Hex(), edited.Account.ID)

			stream := site.stream(t, post.ID)
			require.Equal(t, "after <i>the</i> edit", stream.Content.Raw)
			require.Equal(t, model.ContentFormatText, stream.Content.Format)
			require.Positive(t, stream.EditDate)
			require.True(t, stream.IsPublished())
		})

		t.Run("an edit with no text or warning clears both", func(t *testing.T) {
			edited, err := handler(aliceAuth, txn.PutStatus{Host: site.host, ID: post.ID, MediaIDs: []string{}})
			require.NoError(t, err)
			require.Equal(t, "", edited.Content)
			require.Equal(t, "", edited.SpoilerText)
			require.False(t, edited.Sensitive)
		})

		t.Run("the Stream's address names it too", func(t *testing.T) {
			edited, err := handler(aliceAuth, txn.PutStatus{Host: site.host, ID: post.URI, Status: "edited by address"})
			require.NoError(t, err)
			require.Equal(t, "<p>edited by address</p>", edited.Content)
		})

		t.Run("a domain owner edits another User's post, which stays the author's", func(t *testing.T) {
			edited, err := handler(owner, txn.PutStatus{Host: site.host, ID: post.ID, Status: "moderated"})
			require.NoError(t, err)
			require.Equal(t, "<p>moderated</p>", edited.Content)
			require.Equal(t, alice.UserID.Hex(), edited.Account.ID)

			stream := site.stream(t, post.ID)
			require.Equal(t, alice.UserID, stream.AttributedTo.UserID)
			require.Equal(t, alice.UserID, stream.ParentID)
		})

		t.Run("editing a draft saves it without publishing it", func(t *testing.T) {
			draft := site.m0Draft(t, alice, "draft words")

			edited, err := handler(aliceAuth, txn.PutStatus{Host: site.host, ID: draft.StreamID.Hex(), Status: "new draft words", SpoilerText: "Still A Draft"})
			require.NoError(t, err)
			require.Equal(t, draft.StreamID.Hex(), edited.ID)

			stream := site.stream(t, draft.StreamID.Hex())
			require.False(t, stream.IsPublished())
			require.Equal(t, "new draft words", stream.Content.Raw)
			require.Equal(t, model.ContentFormatText, stream.Content.Format, "an article edited here becomes plain text")
			require.Equal(t, "A Draft", stream.Label, "a content warning never replaces the title")
			require.Equal(t, "Still A Draft", stream.ContentWarning())
		})

		t.Run("a published post whose author is gone cannot be edited", func(t *testing.T) {
			orphan := site.post(t, aliceAuth, "about to lose its author")

			stream := site.stream(t, orphan.ID)
			stream.AttributedTo.UserID = primitive.NewObjectID()
			site.insert(t, "Stream", &stream)

			_, err := handler(owner, txn.PutStatus{Host: site.host, ID: orphan.ID, Status: "moderated"})
			require.True(t, derp.IsNotFound(err))
			require.Equal(t, "Saving edit", derp.Message(err))
		})

		t.Run("a published post that can no longer be published is not edited", func(t *testing.T) {
			stranded := site.post(t, aliceAuth, "about to reply to nothing")

			// The parent's address names nothing, so joining its conversation fails
			stream := site.stream(t, stranded.ID)
			stream.InReplyTo = "not a status"
			site.insert(t, "Stream", &stream)

			_, err := handler(aliceAuth, txn.PutStatus{Host: site.host, ID: stranded.ID, Status: "edited"})
			require.Error(t, err)
			require.Equal(t, "Saving edit", derp.Message(err))
			require.Equal(t, "about to reply to nothing", site.stream(t, stranded.ID).Content.Raw)
		})

		t.Run("a published post with no author is a site page, and cannot be edited", func(t *testing.T) {
			unsigned := site.post(t, aliceAuth, "about to be unsigned")

			stream := site.stream(t, unsigned.ID)
			stream.AttributedTo = model.NewPersonLink()
			site.insert(t, "Stream", &stream)

			_, err := handler(owner, txn.PutStatus{Host: site.host, ID: unsigned.ID, Status: "adopted"})
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			require.Equal(t, "about to be unsigned", site.stream(t, unsigned.ID).Content.Raw)
		})
	})

	t.Run("saveStatusEdit", func(t *testing.T) {
		post := site.post(t, aliceAuth, "saved directly")
		stream := site.stream(t, post.ID)
		stream.Label = "relabelled"

		require.NoError(t, saveStatusEdit(site.factory, site.session(t), &stream))
		require.Equal(t, "relabelled", site.stream(t, post.ID).Label)

		// A failing database stops both the draft's save and the published post's republish
		require.Error(t, saveStatusEdit(broken.factory, broken.session(t), &stream))

		draft := model.NewStream()
		require.Error(t, saveStatusEdit(broken.factory, broken.session(t), &draft))
	})

	t.Run("indexStatus reports a failure and returns", func(t *testing.T) {
		post := site.post(t, aliceAuth, "indexed")
		stream := site.stream(t, post.ID)

		require.NotPanics(t, func() {
			indexStatus(site.factory, site.session(t), &stream)
			indexStatus(broken.factory, broken.session(t), &stream)
		})
	})

	t.Run("PostStatus_Pin and PostStatus_Unpin", func(t *testing.T) {

		pin := PostStatus_Pin(site.server)
		unpin := PostStatus_Unpin(site.server)
		post := site.post(t, aliceAuth, "worth pinning")

		t.Run("a host this server does not serve, and a failing database", func(t *testing.T) {
			_, err := pin(aliceAuth, txn.PostStatus_Pin{Host: m0UnknownHost, ID: post.ID})
			m0RequireMisdirected(t, err)

			_, err = unpin(aliceAuth, txn.PostStatus_Unpin{Host: m0UnknownHost, ID: post.ID})
			m0RequireMisdirected(t, err)

			_, err = PostStatus_Pin(broken.server)(aliceAuth, txn.PostStatus_Pin{Host: broken.host, ID: post.ID})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		})

		t.Run("a status that does not exist", func(t *testing.T) {
			_, err := pin(aliceAuth, txn.PostStatus_Pin{Host: site.host, ID: primitive.NewObjectID().Hex()})
			require.True(t, derp.IsNotFound(err))

			_, err = unpin(aliceAuth, txn.PostStatus_Unpin{Host: site.host, ID: "garbage"})
			require.True(t, derp.IsNotFound(err))
		})

		t.Run("another User and an anonymous caller are refused", func(t *testing.T) {
			for name, auth := range map[string]model.Authorization{"another User": bobAuth, "an anonymous caller": {}} {
				_, err := pin(auth, txn.PostStatus_Pin{Host: site.host, ID: post.ID})
				require.Equal(t, http.StatusForbidden, derp.ErrorCode(err), name)
				require.Equal(t, "Pinning stream", derp.Message(err), name)
			}

			require.False(t, site.stream(t, post.ID).IsFeatured)
		})

		t.Run("a domain owner may not pin a post that is not their own", func(t *testing.T) {
			_, err := pin(owner, txn.PostStatus_Pin{Host: site.host, ID: post.ID})
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
			require.Equal(t, "Only your own posts can be pinned", derp.Message(err))
			require.False(t, site.stream(t, post.ID).IsFeatured)
		})

		t.Run("the author pins, pins again, unpins and unpins again", func(t *testing.T) {
			status, err := pin(aliceAuth, txn.PostStatus_Pin{Host: site.host, ID: post.ID})
			require.NoError(t, err)
			require.True(t, status.Pinned)
			require.Equal(t, post.ID, status.ID)
			require.True(t, site.stream(t, post.ID).IsFeatured)

			status, err = pin(aliceAuth, txn.PostStatus_Pin{Host: site.host, ID: post.URI})
			require.NoError(t, err)
			require.True(t, status.Pinned)

			status, err = unpin(aliceAuth, txn.PostStatus_Unpin{Host: site.host, ID: post.ID})
			require.NoError(t, err)
			require.False(t, status.Pinned)
			require.False(t, site.stream(t, post.ID).IsFeatured)

			status, err = unpin(aliceAuth, txn.PostStatus_Unpin{Host: site.host, ID: post.ID})
			require.NoError(t, err)
			require.False(t, status.Pinned)
		})
	})

	t.Run("DeleteStatus", func(t *testing.T) {

		handler := DeleteStatus(site.server)
		post := site.post(t, aliceAuth, "about to go")

		t.Run("a host this server does not serve, and a failing database", func(t *testing.T) {
			_, err := handler(aliceAuth, txn.DeleteStatus{Host: m0UnknownHost, ID: post.ID})
			m0RequireMisdirected(t, err)

			_, err = DeleteStatus(broken.server)(aliceAuth, txn.DeleteStatus{Host: broken.host, ID: post.ID})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		})

		t.Run("a status that does not exist", func(t *testing.T) {
			for _, id := range []string{"garbage", primitive.NewObjectID().Hex()} {
				_, err := handler(aliceAuth, txn.DeleteStatus{Host: site.host, ID: id})
				require.True(t, derp.IsNotFound(err), "%q", id)
				require.Equal(t, "Loading stream", derp.Message(err))
			}
		})

		t.Run("another User and an anonymous caller are refused, and the post stays", func(t *testing.T) {
			for name, auth := range map[string]model.Authorization{"another User": bobAuth, "an anonymous caller": {}} {
				status, err := handler(auth, txn.DeleteStatus{Host: site.host, ID: post.ID})
				require.Equal(t, http.StatusForbidden, derp.ErrorCode(err), name)
				require.Equal(t, "Deleting stream", derp.Message(err), name)
				require.Equal(t, object.Status{}, status, name)
			}

			require.Equal(t, post.URI, site.stream(t, post.ID).URL)
		})

		t.Run("the author deletes it, and gets the deleted status back", func(t *testing.T) {
			deleted, err := handler(aliceAuth, txn.DeleteStatus{Host: site.host, ID: post.ID})
			require.NoError(t, err)
			require.Equal(t, post.ID, deleted.ID)
			require.Equal(t, "<p>about to go</p>", deleted.Content)
			require.Equal(t, alice.UserID.Hex(), deleted.Account.ID)

			_, err = GetStatus(site.server)(aliceAuth, txn.GetStatus{Host: site.host, ID: post.ID})
			require.True(t, derp.IsNotFound(err))

			_, err = handler(aliceAuth, txn.DeleteStatus{Host: site.host, ID: post.ID})
			require.True(t, derp.IsNotFound(err), "deleting twice is a 404")
		})

		t.Run("the Stream's address names it too", func(t *testing.T) {
			byAddress := site.post(t, aliceAuth, "deleted by address")
			deleted, err := handler(aliceAuth, txn.DeleteStatus{Host: site.host, ID: byAddress.URI})
			require.NoError(t, err)
			require.Equal(t, byAddress.ID, deleted.ID)
		})

		t.Run("a domain owner deletes another User's post", func(t *testing.T) {
			moderated := site.post(t, aliceAuth, "taken down")
			deleted, err := handler(owner, txn.DeleteStatus{Host: site.host, ID: moderated.ID})
			require.NoError(t, err)
			require.Equal(t, alice.UserID.Hex(), deleted.Account.ID)
		})

		t.Run("the author deletes a draft", func(t *testing.T) {
			draft := site.m0Draft(t, alice, "never published")
			deleted, err := handler(aliceAuth, txn.DeleteStatus{Host: site.host, ID: draft.StreamID.Hex()})
			require.NoError(t, err)
			require.Equal(t, draft.StreamID.Hex(), deleted.ID)
		})
	})
}

// m0TestStatusMutes covers muting and unmuting a post in the caller's feed
func m0TestStatusMutes(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	mute := PostStatus_Mute(site.server)
	unmute := PostStatus_Unmute(site.server)

	_, aliceAuth := site.user(t, "mutealice")
	_, bobAuth := site.user(t, "mutebob")

	ada := site.actor(t, "muteada")
	note := site.note(t, "mute", ada, "<p>noisy</p>", nil)
	inFeed := site.newsItem(t, aliceAuth.UserID, note, ada, 7201, nil)

	// state returns the stored state of Alice's feed item
	state := func() string {
		newsItem := model.NewNewsItem()
		require.NoError(t, site.factory.NewsFeed().LoadByID(site.session(t), aliceAuth.UserID, inFeed.NewsItemID, &newsItem))
		return newsItem.StateID
	}

	t.Run("a host this server does not serve, and a failing database", func(t *testing.T) {
		_, err := mute(aliceAuth, txn.PostStatus_Mute{Host: m0UnknownHost, ID: note})
		m0RequireMisdirected(t, err)

		_, err = unmute(aliceAuth, txn.PostStatus_Unmute{Host: m0UnknownHost, ID: note})
		m0RequireMisdirected(t, err)

		_, err = PostStatus_Mute(broken.server)(aliceAuth, txn.PostStatus_Mute{Host: broken.host, ID: note})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Retrieving message", derp.Message(err))

		_, err = PostStatus_Unmute(broken.server)(aliceAuth, txn.PostStatus_Unmute{Host: broken.host, ID: note})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Retrieving message", derp.Message(err))
	})

	t.Run("an ID that names nothing in the feed", func(t *testing.T) {

		for _, id := range []string{primitive.NewObjectID().Hex(), model.EncodeRemoteStatusID(m0Unreachable), "", "garbage"} {
			_, err := mute(aliceAuth, txn.PostStatus_Mute{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)

			_, err = unmute(aliceAuth, txn.PostStatus_Unmute{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
		}

		require.Equal(t, model.NewsItemStateUnread, state())
	})

	t.Run("a post that is not in the caller's own feed", func(t *testing.T) {
		_, err := mute(bobAuth, txn.PostStatus_Mute{Host: site.host, ID: note})
		require.True(t, derp.IsNotFound(err))

		_, err = mute(model.Authorization{}, txn.PostStatus_Mute{Host: site.host, ID: note})
		require.True(t, derp.IsNotFound(err))

		require.Equal(t, model.NewsItemStateUnread, state())
	})

	t.Run("muting, muting again, unmuting and unmuting again", func(t *testing.T) {
		status, err := mute(aliceAuth, txn.PostStatus_Mute{Host: site.host, ID: note})
		require.NoError(t, err)
		require.Equal(t, inFeed.NewsItemID.Hex(), status.ID)
		require.Equal(t, note, status.URI)
		require.Equal(t, model.NewsItemStateMuted, state())

		// This looks wrong: the answer never says the post is muted, and has none of its text
		require.False(t, status.Muted)
		require.Equal(t, "", status.Content)

		_, err = mute(aliceAuth, txn.PostStatus_Mute{Host: site.host, ID: note})
		require.NoError(t, err)
		require.Equal(t, model.NewsItemStateMuted, state())

		// An item that was muted has been seen, so unmuting leaves it read
		status, err = unmute(aliceAuth, txn.PostStatus_Unmute{Host: site.host, ID: note})
		require.NoError(t, err)
		require.Equal(t, inFeed.NewsItemID.Hex(), status.ID)
		require.Equal(t, model.NewsItemStateRead, state())

		_, err = unmute(aliceAuth, txn.PostStatus_Unmute{Host: site.host, ID: note})
		require.NoError(t, err)
		require.Equal(t, model.NewsItemStateRead, state())
	})

	t.Run("every ID that the timeline hands out names it", func(t *testing.T) {
		for _, id := range []string{inFeed.NewsItemID.Hex(), "b" + inFeed.NewsItemID.Hex(), model.EncodeRemoteStatusID(note)} {
			_, err := mute(aliceAuth, txn.PostStatus_Mute{Host: site.host, ID: id})
			require.NoError(t, err, "%q", id)
			require.Equal(t, model.NewsItemStateMuted, state(), "%q", id)

			_, err = unmute(aliceAuth, txn.PostStatus_Unmute{Host: site.host, ID: id})
			require.NoError(t, err, "%q", id)
			require.Equal(t, model.NewsItemStateRead, state(), "%q", id)
		}
	})
}

// m0TestStatusReactions covers favouriting and boosting a post, and undoing each
func m0TestStatusReactions(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	favourite := PostStatus_Favourite(site.server)
	unfavourite := PostStatus_Unfavourite(site.server)
	reblog := PostStatus_Reblog(site.server)
	unreblog := PostStatus_Unreblog(site.server)

	alice, aliceAuth := site.user(t, "reactalice")
	_, bobAuth := site.user(t, "reactbob")

	// RULE: A reaction is refused unless its target's hostname could be a real one, which ".test" is not.
	// This name never resolves, and both documents are served from the cache.
	const ada = "https://m0-remote.example.com/users/reactada"
	const note = "https://m0-remote.example.com/notes/react"

	site.cache(t, map[string]any{"id": ada, "type": "Person", "preferredUsername": "reactada", "name": "Ada", "url": ada})
	site.cache(t, map[string]any{"id": note, "type": "Note", "attributedTo": ada, "content": "<p>likeable</p>", "published": "2021-06-07T08:09:10Z"})

	inFeed := site.newsItem(t, aliceAuth.UserID, note, ada, 7301, nil)

	// responses returns the types of Alice's stored responses to a post
	responses := func(userID primitive.ObjectID, postURL string) []string {
		found, err := site.factory.Response().QueryByUserAndObjects(site.session(t), userID, []string{postURL})
		require.NoError(t, err)

		types := make([]string, len(found))
		for index, response := range found {
			types[index] = response.Type
		}

		return types
	}

	t.Run("a host this server does not serve, and a failing database", func(t *testing.T) {
		_, err := favourite(aliceAuth, txn.PostStatus_Favourite{Host: m0UnknownHost, ID: inFeed.NewsItemID.Hex()})
		m0RequireMisdirected(t, err)

		_, err = unfavourite(aliceAuth, txn.PostStatus_Unfavourite{Host: m0UnknownHost, ID: inFeed.NewsItemID.Hex()})
		m0RequireMisdirected(t, err)

		_, err = reblog(aliceAuth, txn.PostStatus_Reblog{Host: m0UnknownHost, ID: inFeed.NewsItemID.Hex()})
		m0RequireMisdirected(t, err)

		_, err = unreblog(aliceAuth, txn.PostStatus_Unreblog{Host: m0UnknownHost, ID: inFeed.NewsItemID.Hex()})
		m0RequireMisdirected(t, err)

		_, err = PostStatus_Favourite(broken.server)(aliceAuth, txn.PostStatus_Favourite{Host: broken.host, ID: inFeed.NewsItemID.Hex()})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Loading user", derp.Message(err))
	})

	t.Run("a caller who is not a User here", func(t *testing.T) {
		_, err := favourite(model.Authorization{}, txn.PostStatus_Favourite{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, "Loading user", derp.Message(err))
	})

	t.Run("a status that does not exist", func(t *testing.T) {
		for _, id := range []string{"garbage", primitive.NewObjectID().Hex(), "b" + primitive.NewObjectID().Hex()} {
			status, err := favourite(aliceAuth, txn.PostStatus_Favourite{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
			require.Equal(t, "Loading message", derp.Message(err))
			require.Equal(t, object.Status{}, status)
		}

		_, err := favourite(aliceAuth, txn.PostStatus_Favourite{Host: site.host, ID: ""})
		require.True(t, derp.IsNotFound(err))
	})

	t.Run("a post in the feed is favourited, twice, and unfavourited, twice", func(t *testing.T) {
		status, err := favourite(aliceAuth, txn.PostStatus_Favourite{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.Equal(t, inFeed.NewsItemID.Hex(), status.ID)
		require.Equal(t, "<p>likeable</p>", status.Content)
		require.True(t, status.Favourited)
		require.False(t, status.Reblogged)
		require.Equal(t, []string{"Like"}, responses(alice.UserID, note))

		status, err = favourite(aliceAuth, txn.PostStatus_Favourite{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.True(t, status.Favourited)
		require.Equal(t, []string{"Like"}, responses(alice.UserID, note), "a repeated favourite stores nothing more")

		status, err = unfavourite(aliceAuth, txn.PostStatus_Unfavourite{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.False(t, status.Favourited)
		require.Empty(t, responses(alice.UserID, note))

		status, err = unfavourite(aliceAuth, txn.PostStatus_Unfavourite{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.False(t, status.Favourited)
	})

	t.Run("a post in the feed is boosted and unboosted, by its address too", func(t *testing.T) {
		status, err := reblog(aliceAuth, txn.PostStatus_Reblog{Host: site.host, ID: note})
		require.NoError(t, err)
		require.Equal(t, inFeed.NewsItemID.Hex(), status.ID)
		require.True(t, status.Reblogged)
		require.False(t, status.Favourited)
		require.Nil(t, status.Reblog, "the answer is the post itself, not a wrapper around it")
		require.Equal(t, []string{"Announce"}, responses(alice.UserID, note))

		status, err = unreblog(aliceAuth, txn.PostStatus_Unreblog{Host: site.host, ID: model.EncodeRemoteStatusID(note)})
		require.NoError(t, err)
		require.Equal(t, inFeed.NewsItemID.Hex(), status.ID)
		require.False(t, status.Reblogged)
		require.Empty(t, responses(alice.UserID, note))
	})

	t.Run("a post that is not in the caller's feed is reached by its encoded address", func(t *testing.T) {
		status, err := favourite(bobAuth, txn.PostStatus_Favourite{Host: site.host, ID: model.EncodeRemoteStatusID(note)})
		require.NoError(t, err)
		require.Equal(t, model.EncodeRemoteStatusID(note), status.ID)
		require.Equal(t, "<p>likeable</p>", status.Content)
		require.True(t, status.Favourited)
		require.Equal(t, []string{"Like"}, responses(bobAuth.UserID, note))

		status, err = unfavourite(bobAuth, txn.PostStatus_Unfavourite{Host: site.host, ID: model.EncodeRemoteStatusID(note)})
		require.NoError(t, err)
		require.False(t, status.Favourited)

		// Another User's feed item is not a way in
		_, err = favourite(bobAuth, txn.PostStatus_Favourite{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.True(t, derp.IsNotFound(err))
	})

	t.Run("a post on a hostname that could never be real cannot be reacted to", func(t *testing.T) {
		reserved := site.note(t, "reserved", site.actor(t, "reactreserved"), "<p>cached, but on a reserved name</p>", nil)

		_, err := favourite(bobAuth, txn.PostStatus_Favourite{Host: site.host, ID: model.EncodeRemoteStatusID(reserved)})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
		require.Equal(t, "Saving response", derp.Message(err))
	})

	t.Run("a post that cannot be read cannot be reacted to", func(t *testing.T) {
		status, err := favourite(bobAuth, txn.PostStatus_Favourite{Host: site.host, ID: model.EncodeRemoteStatusID(m0Unreachable)})
		require.Error(t, err)
		require.Equal(t, "Saving response", derp.Message(err))
		require.Equal(t, object.Status{}, status)
		require.Empty(t, responses(bobAuth.UserID, m0Unreachable))

		// Undoing a reaction that was never made reads nothing, so it fails only when the post is shown
		_, err = unfavourite(bobAuth, txn.PostStatus_Unfavourite{Host: site.host, ID: model.EncodeRemoteStatusID(m0Unreachable)})
		require.Error(t, err)
		require.Equal(t, "Loading post", derp.Message(err))
	})

	t.Run("a post made on this server", func(t *testing.T) {
		post := site.post(t, aliceAuth, "a local post")
		site.cacheStatus(t, post)

		status, err := favourite(bobAuth, txn.PostStatus_Favourite{Host: site.host, ID: post.ID})
		require.NoError(t, err)
		require.Equal(t, post.ID, status.ID)
		require.True(t, status.Favourited)
		require.Equal(t, alice.UserID.Hex(), status.Account.ID)

		status, err = reblog(bobAuth, txn.PostStatus_Reblog{Host: site.host, ID: post.URI})
		require.NoError(t, err)
		require.True(t, status.Favourited)
		require.True(t, status.Reblogged)

		status, err = unreblog(bobAuth, txn.PostStatus_Unreblog{Host: site.host, ID: post.ID})
		require.NoError(t, err)
		require.True(t, status.Favourited)
		require.False(t, status.Reblogged)

		status, err = unfavourite(bobAuth, txn.PostStatus_Unfavourite{Host: site.host, ID: post.ID})
		require.NoError(t, err)
		require.False(t, status.Favourited)
	})

	t.Run("a draft cannot be reacted to by anyone but its author", func(t *testing.T) {
		draft := site.m0Draft(t, alice, "secret words")

		status, err := favourite(bobAuth, txn.PostStatus_Favourite{Host: site.host, ID: draft.StreamID.Hex()})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "Viewing stream", derp.Message(err))
		require.Equal(t, object.Status{}, status)
	})

	t.Run("a post by an account the caller has blocked", func(t *testing.T) {
		_, carolAuth := site.user(t, "reactcarol")
		site.rule(t, carolAuth.UserID, model.RuleTypeActor, model.RuleActionBlock, ada)

		_, err := favourite(carolAuth, txn.PostStatus_Favourite{Host: site.host, ID: model.EncodeRemoteStatusID(note)})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "Saving response", derp.Message(err))
	})
}
