package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// TestAcceptQuoteActivity pins the Accept that answers a QuoteRequest: Mastodon matches it to the request
// by the embedded id, and reads the QuoteAuthorization from its result
func TestAcceptQuoteActivity(t *testing.T) {

	authorizationURL := "https://local.example/my-post/pub/quoteAuthorization/123412341234123412341234"
	accept := acceptQuoteActivity("https://local.example/@author", newQuoteRequest(), authorizationURL)

	require.Equal(t, sliceof.Any{vocab.ContextTypeActivityStreams, vocab.ContextTypeQuotePosts}, accept[vocab.AtContext])
	require.Equal(t, authorizationURL+"#accept", accept.GetString(vocab.PropertyID))
	require.Equal(t, vocab.ActivityTypeAccept, accept.GetString(vocab.PropertyType))
	require.Equal(t, "https://local.example/@author", accept.GetString(vocab.PropertyActor))
	require.Equal(t, authorizationURL, accept.GetString(vocab.PropertyResult))
	require.Equal(t, []string{"https://remote.example/users/bob"}, accept[vocab.PropertyTo])

	// The QuoteRequest is embedded by reference, and the inlined quote post is reduced to its id
	require.Equal(t, mapof.Any{
		vocab.PropertyID:         "https://remote.example/users/bob#quote_requests/1",
		vocab.PropertyType:       vocab.ActivityTypeQuoteRequest,
		vocab.PropertyActor:      "https://remote.example/users/bob",
		vocab.PropertyObject:     "https://local.example/my-post",
		vocab.PropertyInstrument: "https://remote.example/users/bob/statuses/1",
	}, accept[vocab.PropertyObject])
}

// TestAcceptQuoteActivity_LinkedInstrument pins that a QuoteRequest whose quote post is a bare link
// produces the same Accept as one that inlines it
func TestAcceptQuoteActivity_LinkedInstrument(t *testing.T) {

	quoteRequest := newQuoteRequest()
	quoteRequest.SetProperty(vocab.PropertyInstrument, "https://remote.example/users/bob/statuses/1")

	accept := acceptQuoteActivity("https://local.example/@author", quoteRequest, "https://local.example/my-post/pub/quoteAuthorization/1")
	object, ok := accept[vocab.PropertyObject].(mapof.Any)
	require.True(t, ok)
	require.Equal(t, "https://remote.example/users/bob/statuses/1", object.GetString(vocab.PropertyInstrument))
}

// newQuoteRequest returns a QuoteRequest shaped like Mastodon's, with the quote post inlined
func newQuoteRequest() streams.Document {
	return streams.NewDocument(mapof.Any{
		vocab.PropertyID:     "https://remote.example/users/bob#quote_requests/1",
		vocab.PropertyType:   vocab.ActivityTypeQuoteRequest,
		vocab.PropertyActor:  "https://remote.example/users/bob",
		vocab.PropertyObject: "https://local.example/my-post",
		vocab.PropertyInstrument: mapof.Any{
			vocab.PropertyID:           "https://remote.example/users/bob/statuses/1",
			vocab.PropertyType:         "Note",
			vocab.PropertyAttributedTo: "https://remote.example/users/bob",
			vocab.PropertyContent:      "<p>Look at this</p>",
			vocab.PropertyQuote:        "https://local.example/my-post",
		},
	})
}

// TestDeleteQuoteAuthorizationActivity pins the Delete that revokes a quote, in the shape that routes
// to Mastodon's revoke_quote: an embedded object typed QuoteAuthorization, signed by the quoted author
func TestDeleteQuoteAuthorizationActivity(t *testing.T) {

	authorization := mapof.Any{
		vocab.AtContext:                 sliceof.Any{vocab.ContextTypeActivityStreams},
		vocab.PropertyID:                "https://local.example/my-post/pub/quoteAuthorization/1",
		vocab.PropertyType:              vocab.ObjectTypeQuoteAuthorization,
		vocab.PropertyAttributedTo:      "https://local.example/@author",
		vocab.PropertyInteractingObject: "https://remote.example/users/bob/statuses/1",
		vocab.PropertyInteractionTarget: "https://local.example/my-post",
	}

	remove := deleteQuoteAuthorizationActivity("https://local.example/@author", authorization, "https://remote.example/users/bob", "https://local.example/@author/pub/followers")

	require.Equal(t, "https://local.example/my-post/pub/quoteAuthorization/1#delete", remove.GetString(vocab.PropertyID))
	require.Equal(t, vocab.ActivityTypeDelete, remove.GetString(vocab.PropertyType))
	require.Equal(t, "https://local.example/@author", remove.GetString(vocab.PropertyActor))
	require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic, "https://remote.example/users/bob"}, remove[vocab.PropertyTo])
	require.Equal(t, []string{"https://local.example/@author/pub/followers"}, remove[vocab.PropertyCC])

	// The embedded QuoteAuthorization keeps every field but its @context
	object, ok := remove[vocab.PropertyObject].(mapof.Any)
	require.True(t, ok)
	require.NotContains(t, object, vocab.AtContext)
	require.Equal(t, vocab.ObjectTypeQuoteAuthorization, object.GetString(vocab.PropertyType))
	require.Equal(t, "https://local.example/my-post/pub/quoteAuthorization/1", object.GetString(vocab.PropertyID))
	require.Len(t, object, 5)

	// The caller's QuoteAuthorization is not modified
	require.Contains(t, authorization, vocab.AtContext)
}

// TestDeleteQuoteAuthorizationActivity_NoQuoter pins that a Delete for a quote post that no longer
// names its author is addressed to Public and the followers, with no empty recipient
func TestDeleteQuoteAuthorizationActivity_NoQuoter(t *testing.T) {

	authorization := mapof.Any{vocab.PropertyID: "https://local.example/my-post/pub/quoteAuthorization/1"}
	remove := deleteQuoteAuthorizationActivity("https://local.example/@author", authorization, "", "https://local.example/@author/pub/followers")

	require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic}, remove[vocab.PropertyTo])
	require.Equal(t, []string{"https://local.example/@author/pub/followers"}, remove[vocab.PropertyCC])
}

// TestOutbox_DeliverDeleteQuoteAuthorization pins that the Delete is rebuilt from a queued task's
// plain-string arguments into the same QuoteAuthorization that was served
func TestOutbox_DeliverDeleteQuoteAuthorization(t *testing.T) {

	tasks := postcommit.NewTasks()
	session := spooledSession{Session: itemSession{store: &itemStore{}}, tasks: tasks}
	service := Outbox{host: "https://local.example"}

	authorization := model.QuoteAuthorizationJSONLD(
		"https://local.example/my-post/pub/quoteAuthorization/1",
		"https://local.example/@author",
		"https://remote.example/users/bob/statuses/1",
		"https://local.example/my-post",
	)

	// Queue the lookup task, then deliver from the arguments it stored
	service.SendDeleteQuoteAuthorization(session, "https://local.example/@author", authorization, "https://local.example/@author/pub/followers")

	queued := tasks.Drain()
	require.Len(t, queued, 1)
	require.Equal(t, TaskSendDeleteQuoteAuthorization, queued[0].Name)

	for name, value := range queued[0].Arguments {
		require.IsType(t, "", value, "argument %q must be a string, which the stored queue returns unchanged", name)
	}

	service.DeliverDeleteQuoteAuthorization(session, queued[0].Arguments, "https://remote.example/users/bob")

	delivered := tasks.Drain()
	require.Len(t, delivered, 1)
	require.Equal(t, sender.OutboxSendToAllRecipients, delivered[0].Name)

	remove := delivered[0].Arguments
	require.Equal(t, "https://local.example/@author", remove.GetString(vocab.PropertyActor))
	require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic, "https://remote.example/users/bob"}, remove[vocab.PropertyTo])

	object, ok := remove[vocab.PropertyObject].(mapof.Any)
	require.True(t, ok)
	delete(authorization, vocab.AtContext)
	require.Equal(t, authorization, object)
}

/******************************************
 * Pinning tests for the queued single sends
 ******************************************/

// svcbOutboxSend returns a legacy Outbox on local.example, a session that spools its tasks, and the spool
func svcbOutboxSend() (Outbox, spooledSession, *postcommit.Tasks) {

	tasks := postcommit.NewTasks()
	session := spooledSession{Session: itemSession{store: &itemStore{}}, tasks: tasks}

	return Outbox{host: "https://local.example"}, session, tasks
}

// svcbOneSend returns the arguments of the only task in the spool, which must be a send to all recipients
func svcbOneSend(t *testing.T, tasks *postcommit.Tasks) mapof.Any {

	t.Helper()

	queued := tasks.Drain()
	require.Len(t, queued, 1)
	require.Equal(t, sender.OutboxSendToAllRecipients, queued[0].Name)

	return queued[0].Arguments
}

// TestOutbox_SendAccept pins the Accept that answers a Follow: it embeds the Follow and goes to its actor
func TestOutbox_SendAccept(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	follow := mapof.Any{
		vocab.PropertyID:     "https://remote.example/follows/1",
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  "https://example.org/users/bob",
		vocab.PropertyObject: "https://local.example/@alice",
	}

	// The actor is a bare URL, which the Accept reads by loading it through the document's client
	client := svcbClient{"https://example.org/users/bob": mapof.Any{vocab.PropertyID: "https://example.org/users/bob", vocab.PropertyType: vocab.ActorTypePerson}}

	service.SendAccept(session, "https://local.example/@alice", "https://local.example/@alice/pub/accept/1", streams.NewDocument(follow, streams.WithClient(client)))

	accept := svcbOneSend(t, tasks)
	require.Equal(t, vocab.ContextTypeActivityStreams, accept[vocab.AtContext])
	require.Equal(t, "https://local.example/@alice/pub/accept/1", accept[vocab.PropertyID])
	require.Equal(t, vocab.ActivityTypeAccept, accept[vocab.PropertyType])
	require.Equal(t, "https://local.example/@alice", accept[vocab.PropertyActor])
	require.Equal(t, follow, accept[vocab.PropertyObject])
	require.Equal(t, []string{"https://example.org/users/bob"}, accept[vocab.PropertyTo])
}

// TestOutbox_SendAccept_Actors pins who an Accept is addressed to for each shape of the accepted activity's actor
func TestOutbox_SendAccept_Actors(t *testing.T) {

	// check sends an Accept of an activity with the given actor, and compares its recipients
	check := func(name string, actor any, expected []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			service, session, tasks := svcbOutboxSend()
			activity := mapof.Any{vocab.PropertyType: vocab.ActivityTypeFollow}

			if actor != nil {
				activity[vocab.PropertyActor] = actor
			}

			service.SendAccept(session, "https://local.example/@alice", "", streams.NewDocument(activity))
			require.Equal(t, expected, svcbOneSend(t, tasks)[vocab.PropertyTo])
		})
	}

	check("no actor addresses no one", nil, nil)
	check("an embedded actor is addressed by its id", mapof.Any{vocab.PropertyID: "https://remote.example/users/bob"}, []string{"https://remote.example/users/bob"})
	check("a list that begins with an embedded actor addresses every actor", sliceof.Any{mapof.Any{vocab.PropertyID: "https://a.example/1"}, "https://b.example/2"}, []string{"https://a.example/1", "https://b.example/2"})

	// Actor() loads a bare URL through the document's client, and these documents have none, so the
	// actor comes back nil and the Accept reaches no one.  This looks wrong: ActorID() would name it.
	check("a bare URL that cannot be loaded addresses no one", "https://example.org/users/bob", nil)
	check("a list of bare URLs that cannot be loaded addresses no one", sliceof.Any{"https://a.example/1", "https://b.example/2"}, nil)
	check("a list of strings that cannot be loaded addresses no one", []string{"https://a.example/1", "https://b.example/2"}, nil)
}

// TestOutbox_SendAccept_NilDocument pins that an Accept of a nil document is still queued, addressed to no one
func TestOutbox_SendAccept_NilDocument(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.SendAccept(session, "", "", streams.NilDocument())

	accept := svcbOneSend(t, tasks)
	require.Equal(t, "", accept[vocab.PropertyActor])
	require.Equal(t, "", accept[vocab.PropertyID])
	require.Empty(t, accept[vocab.PropertyTo])
}

// TestOutbox_SendRejectFollow pins the Reject of a Follow, which describes the Follow by its actor and object
func TestOutbox_SendRejectFollow(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.SendRejectFollow(session, "https://local.example/@alice", "https://local.example/@alice/pub/reject/1", "https://remote.example/users/bob")

	reject := svcbOneSend(t, tasks)
	require.Equal(t, mapof.Any{
		vocab.AtContext:     vocab.ContextTypeActivityStreams,
		vocab.PropertyID:    "https://local.example/@alice/pub/reject/1",
		vocab.PropertyType:  vocab.ActivityTypeReject,
		vocab.PropertyActor: "https://local.example/@alice",
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType:   vocab.ActivityTypeFollow,
			vocab.PropertyActor:  "https://remote.example/users/bob",
			vocab.PropertyObject: "https://local.example/@alice",
		},
		vocab.PropertyTo: []string{"https://remote.example/users/bob"},
	}, reject)
}

// TestOutbox_SendRejectFollow_EmptyFollower pins that an empty follower is still queued, addressed to an empty string
func TestOutbox_SendRejectFollow_EmptyFollower(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.SendRejectFollow(session, "", "", "")

	require.Equal(t, []string{""}, svcbOneSend(t, tasks)[vocab.PropertyTo])
}

// TestOutbox_SendFollow pins the Follow, addressed to the actor it follows and dated now
func TestOutbox_SendFollow(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.SendFollow(session, "https://local.example/@alice", "https://local.example/@alice/pub/following/1", "https://remote.example/users/bob")

	follow := svcbOneSend(t, tasks)
	require.NotEmpty(t, follow[vocab.PropertyPublished])
	delete(follow, vocab.PropertyPublished)

	require.Equal(t, mapof.Any{
		vocab.AtContext:      vocab.ContextTypeActivityStreams,
		vocab.PropertyID:     "https://local.example/@alice/pub/following/1",
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  "https://local.example/@alice",
		vocab.PropertyObject: "https://remote.example/users/bob",
		vocab.PropertyTo:     []string{"https://remote.example/users/bob"},
	}, follow)
}

// TestOutbox_SendUndoFollow pins the Undo, which embeds the Follow and goes to the actor that was followed
func TestOutbox_SendUndoFollow(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	follow := mapof.Any{
		vocab.PropertyID:     "https://local.example/@alice/pub/following/1",
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  "https://local.example/@alice",
		vocab.PropertyObject: "https://remote.example/users/bob",
	}

	service.SendUndoFollow(session, "https://local.example/@alice", follow)

	undo := svcbOneSend(t, tasks)
	require.NotEmpty(t, undo[vocab.PropertyPublished])
	require.Equal(t, vocab.ActivityTypeUndo, undo[vocab.PropertyType])
	require.Equal(t, "https://local.example/@alice", undo[vocab.PropertyActor])
	require.Equal(t, follow, undo[vocab.PropertyObject])
	require.Equal(t, []string{"https://remote.example/users/bob"}, undo[vocab.PropertyTo])
	require.NotContains(t, undo, vocab.PropertyID, "the Undo is sent with no id of its own")
}

// TestOutbox_SendUndoFollow_NilFollow pins that a nil Follow is still queued, addressed to an empty string
func TestOutbox_SendUndoFollow_NilFollow(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.SendUndoFollow(session, "https://local.example/@alice", nil)

	undo := svcbOneSend(t, tasks)
	require.Equal(t, []string{""}, undo[vocab.PropertyTo])
	require.Nil(t, undo[vocab.PropertyObject])
}

// TestOutbox_SendAnnounce pins the boost: to Public as the full IRI, copied to the followers collection
func TestOutbox_SendAnnounce(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	note := mapof.Any{
		vocab.PropertyID:   "https://remote.example/notes/1",
		vocab.PropertyType: vocab.ObjectTypeNote,
		vocab.PropertyTo:   "https://remote.example/users/carol",
	}

	service.SendAnnounce(session, "https://local.example/@alice", "https://local.example/@alice/pub/shared/1", streams.NewDocument(note), "https://local.example/@alice/pub/followers")

	announce := svcbOneSend(t, tasks)
	require.NotEmpty(t, announce[vocab.PropertyPublished])
	require.Equal(t, "https://local.example/@alice/pub/shared/1", announce[vocab.PropertyID])
	require.Equal(t, vocab.ActivityTypeAnnounce, announce[vocab.PropertyType])
	require.Equal(t, "https://local.example/@alice", announce[vocab.PropertyActor])
	require.Equal(t, note, announce[vocab.PropertyObject])
	require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic}, announce[vocab.PropertyTo])
	require.Equal(t, []string{"https://local.example/@alice/pub/followers"}, announce[vocab.PropertyCC], "the boosted post's own audience is not addressed")
}

// TestOutbox_SendAnnounce_LinkedObject pins that an object given as a bare URL is embedded as a map holding only its id
func TestOutbox_SendAnnounce_LinkedObject(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.SendAnnounce(session, "https://local.example/@alice", "", streams.NewDocument("https://remote.example/notes/1"), "")

	announce := svcbOneSend(t, tasks)
	require.Equal(t, "https://remote.example/notes/1", streams.NewDocument(announce[vocab.PropertyObject]).ID())
	require.Equal(t, []string{""}, announce[vocab.PropertyCC])
}

// TestOutbox_SendAcceptQuote pins that the queued task is the Accept that acceptQuoteActivity builds
func TestOutbox_SendAcceptQuote(t *testing.T) {

	service, session, tasks := svcbOutboxSend()
	authorizationURL := "https://local.example/my-post/pub/quoteAuthorization/1"

	service.SendAcceptQuote(session, "https://local.example/@author", newQuoteRequest(), authorizationURL)

	accept := svcbOneSend(t, tasks)
	require.Equal(t, acceptQuoteActivity("https://local.example/@author", newQuoteRequest(), authorizationURL), accept)
	require.Equal(t, authorizationURL+"#accept", accept[vocab.PropertyID])
	require.Equal(t, []string{"https://remote.example/users/bob"}, accept[vocab.PropertyTo])
}

// TestAcceptQuoteActivity_NilRequest pins the Accept built from a nil QuoteRequest: every reference is empty
func TestAcceptQuoteActivity_NilRequest(t *testing.T) {

	accept := acceptQuoteActivity("", streams.NilDocument(), "")

	require.Equal(t, "#accept", accept[vocab.PropertyID])
	require.Equal(t, "", accept[vocab.PropertyResult])
	require.Equal(t, []string{""}, accept[vocab.PropertyTo])
	require.Equal(t, mapof.Any{
		vocab.PropertyID:         "",
		vocab.PropertyType:       vocab.ActivityTypeQuoteRequest,
		vocab.PropertyActor:      "",
		vocab.PropertyObject:     "",
		vocab.PropertyInstrument: "",
	}, accept[vocab.PropertyObject])
}

// TestOutbox_SendDeleteQuoteAuthorization_NilAuthorization pins that a nil authorization queues a task of empty strings
func TestOutbox_SendDeleteQuoteAuthorization_NilAuthorization(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.SendDeleteQuoteAuthorization(session, "https://local.example/@author", nil, "https://local.example/@author/pub/followers")

	queued := tasks.Drain()
	require.Len(t, queued, 1)
	require.Equal(t, TaskSendDeleteQuoteAuthorization, queued[0].Name)
	require.Equal(t, mapof.Any{
		"hostname":      "https://local.example",
		"actor":         "https://local.example/@author",
		"followers":     "https://local.example/@author/pub/followers",
		"authorization": "",
		"attributedTo":  "",
		"quote":         "",
		"target":        "",
	}, queued[0].Arguments)
}

// TestOutbox_DeliverDeleteQuoteAuthorization_EmptyArguments pins the Delete built from a task with no arguments
func TestOutbox_DeliverDeleteQuoteAuthorization_EmptyArguments(t *testing.T) {

	service, session, tasks := svcbOutboxSend()

	service.DeliverDeleteQuoteAuthorization(session, nil, "")

	remove := svcbOneSend(t, tasks)
	require.Equal(t, "#delete", remove[vocab.PropertyID])
	require.Equal(t, "", remove[vocab.PropertyActor])
	require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic}, remove[vocab.PropertyTo])
	require.Equal(t, []string{""}, remove[vocab.PropertyCC])
}

// TestDeleteQuoteAuthorizationActivity_KeepsItsArgument pins that building the Delete leaves the authorization's @context in place
func TestDeleteQuoteAuthorizationActivity_KeepsItsArgument(t *testing.T) {

	authorization := mapof.Any{vocab.AtContext: "https://example.com/context", vocab.PropertyID: "https://local.example/auth/1"}

	remove := deleteQuoteAuthorizationActivity("https://local.example/@author", authorization, "", "")

	require.Equal(t, "https://example.com/context", authorization[vocab.AtContext])
	require.Equal(t, mapof.Any{vocab.PropertyID: "https://local.example/auth/1"}, remove[vocab.PropertyObject])
}

// TestDeleteQuoteAuthorizationActivity_NilAuthorization pins that a nil authorization builds a Delete with no object
func TestDeleteQuoteAuthorizationActivity_NilAuthorization(t *testing.T) {

	remove := deleteQuoteAuthorizationActivity("https://local.example/@author", nil, "https://remote.example/users/bob", "")

	require.Equal(t, "#delete", remove[vocab.PropertyID])
	require.Empty(t, remove[vocab.PropertyObject])
	require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic, "https://remote.example/users/bob"}, remove[vocab.PropertyTo])
}

// FuzzAcceptQuoteActivity checks that the Accept is built from any strings without a panic, and names what it was given
func FuzzAcceptQuoteActivity(f *testing.F) {

	f.Add("https://local.example/@author", "https://remote.example/req/1", "https://remote.example/users/bob", "https://local.example/auth/1")
	f.Add("", "", "", "")
	f.Add("\xff", "urn:uuid:1", " ", "#")

	f.Fuzz(func(t *testing.T, actorURL string, requestID string, requestActor string, authorizationURL string) {

		request := streams.NewDocument(mapof.Any{
			vocab.PropertyID:    requestID,
			vocab.PropertyType:  vocab.ActivityTypeQuoteRequest,
			vocab.PropertyActor: requestActor,
		})

		accept := acceptQuoteActivity(actorURL, request, authorizationURL)

		require.Equal(t, authorizationURL+"#accept", accept[vocab.PropertyID])
		require.Equal(t, authorizationURL, accept[vocab.PropertyResult])
		require.Equal(t, actorURL, accept[vocab.PropertyActor])
		require.Equal(t, []string{requestActor}, accept[vocab.PropertyTo])
	})
}

// FuzzDeleteQuoteAuthorizationActivity checks that the Delete addresses the quoter only when one is named
func FuzzDeleteQuoteAuthorizationActivity(f *testing.F) {

	f.Add("https://local.example/@author", "https://local.example/auth/1", "https://remote.example/users/bob", "https://local.example/@author/pub/followers")
	f.Add("", "", "", "")
	f.Add("\xff", "\x00", " ", "\n")

	f.Fuzz(func(t *testing.T, actorURL string, authorizationID string, quoterURL string, followersURL string) {

		authorization := mapof.Any{vocab.AtContext: "context", vocab.PropertyID: authorizationID}
		remove := deleteQuoteAuthorizationActivity(actorURL, authorization, quoterURL, followersURL)

		require.Equal(t, authorizationID+"#delete", remove[vocab.PropertyID])
		require.Equal(t, []string{followersURL}, remove[vocab.PropertyCC])

		if quoterURL == "" {
			require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic}, remove[vocab.PropertyTo])
		} else {
			require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic, quoterURL}, remove[vocab.PropertyTo])
		}
	})
}
