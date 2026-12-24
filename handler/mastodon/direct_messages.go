package mastodon

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/toot/object"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// directMessageStatusForURL builds the Status of a direct message in the User's inbox, and returns
// the address of the message it replies to, or FALSE when the inbox has no such message
func directMessageStatusForURL(client streams.Client, factory *service.Factory, session data.Session, auth model.Authorization, url string, accounts *accountMemo) (object.Status, string, bool) {

	message, found := directMessageDocument(factory.Inbox(), session, client, auth.UserID, url)

	if !found {
		return object.Status{}, "", false
	}

	return directMessageDocumentStatus(client, factory, session, auth, message, accounts), message.InReplyTo().ID(), true
}

// directMessageDocumentStatus builds the Status of a direct message that has already been read
func directMessageDocumentStatus(client streams.Client, factory *service.Factory, session data.Session, auth model.Authorization, message streams.Document, accounts *accountMemo) object.Status {

	status := documentToStatus(message, accountForActor(client, factory, session, auth, model.DocumentAuthorURL(message), accounts))
	status.Visibility = "direct"

	// Name the message this one replies to, from the inbox when it is there
	parentURL := message.InReplyTo().ID()

	if parent, found := directMessageDocument(factory.Inbox(), session, client, auth.UserID, parentURL); found {
		status.InReplyToID = model.EncodeRemoteStatusID(parentURL)
		status.InReplyToAccountID = resolveAccountID(factory, session, model.DocumentAuthorURL(parent))
	} else {
		applyRemoteReply(&status, client, factory, session, message)
	}

	applyLinkCard(factory, session, &status)
	return status
}

// directMessageRepliesTo lists the direct messages under another one, in thread order
func directMessageRepliesTo(client streams.Client, factory *service.Factory, session data.Session, auth model.Authorization, url string) []object.Status {

	const location = "handler.mastodon.directMessageRepliesTo"

	// Read the User's latest direct messages
	messages, err := queryDirectMessages(factory.Inbox(), session, client, exp.Equal("userId", auth.UserID), conversationScan)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Querying inbox", url))
		return []object.Status{}
	}

	// Group them under the message that each one replies to
	accounts := newAccountMemo()
	children := map[string][]threadNode{}

	for _, message := range messages {

		parentURL := message.InReplyTo().ID()

		children[parentURL] = append(children[parentURL], threadNode{
			URL:       message.ID(),
			Published: message.Published().Unix(),
			Build: func() object.Status {
				return directMessageDocumentStatus(client, factory, session, auth, message, accounts)
			},
		})
	}

	// Walk down from the starting message
	childrenOf := func(url string) []threadNode { return children[url] }
	result := []object.Status{}

	for _, node := range flattenThread(url, childrenOf, contextMaxDescendants, contextMaxDepth) {
		result = append(result, node.Build())
	}

	markReacted(factory, session, auth.UserID, result)
	markBookmarked(factory, session, auth.UserID, result)

	return result
}

// directMessageDocument finds a direct message, sent or received, in the User's own inbox
func directMessageDocument(inboxService *service.Inbox, session data.Session, client streams.Client, userID primitive.ObjectID, url string) (streams.Document, bool) {

	const location = "handler.mastodon.directMessageDocument"

	if url == "" {
		return streams.NilDocument(), false
	}

	// RULE: Only this User's inbox is searched, so nobody can read another person's messages
	criteria := exp.Equal("userId", userID).AndEqual("objectId", url)
	messages, err := queryDirectMessages(inboxService, session, client, criteria, conversationScan)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Querying inbox", url))
		return streams.NilDocument(), false
	}

	if len(messages) == 0 {
		return streams.NilDocument(), false
	}

	// Slide into those DMs
	return messages[0], true
}

// queryDirectMessages returns the latest version of each direct message that matches, newest first
func queryDirectMessages(inboxService *service.Inbox, session data.Session, client streams.Client, criteria exp.Expression, limit int64) ([]streams.Document, error) {

	criteria = criteria.AndEqual("isDirect", true).
		AndIn("activityType", []string{vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate, vocab.ActivityTypeDelete})

	rows, err := inboxService.Query(session, criteria, option.SortDesc("_id"), option.MaxRows(limit))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.queryDirectMessages", "Querying inbox")
	}

	return latestDirectMessages(rows, client), nil
}

// latestDirectMessages reduces inbox rows, newest first, to the latest version of each message
func latestDirectMessages(rows []model.InboxActivity, client streams.Client) []streams.Document {

	type version struct{ url, actor string }

	result := make([]streams.Document, 0, len(rows))
	done := map[version]bool{}

	for _, row := range rows {

		// Rows are newest first, so the first one from each actor settles the message
		key := version{url: row.ObjectID, actor: row.ActorID}

		if done[key] {
			continue
		}

		// RULE: A Delete hides only the message that its own actor wrote
		if row.ActivityType == vocab.ActivityTypeDelete {
			done[key] = true
			continue
		}

		message := streams.NewDocument(row.RawActivity, streams.WithClient(client)).Object()

		// RULE: A message counts only from its own author, on the server its address names
		if model.DocumentAuthorURL(message) != row.ActorID || message.ID() != row.ObjectID || !sameHost(row.ActorID, row.ObjectID) {
			continue
		}

		done[key] = true
		result = append(result, message)
	}

	return result
}
