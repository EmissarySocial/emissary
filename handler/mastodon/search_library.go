package mastodon

import (
	"context"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
)

// searchLibrary finds the posts that the User bookmarked, liked, or was mentioned in, that match the
// query, ready to build
func searchLibrary(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]foundStatus, error) {

	local, remote, err := factory.User().SearchLibrary(ctx, session, auth, parsed)

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchLibrary", "Searching bookmarks, likes, and mentions")
	}

	// Filters check a post on this server once it is built, since its attachments are read then
	result := make([]foundStatus, 0, len(local)+len(remote))

	for index := range local {
		if status := tootStream(factory, session, &local[index]); parsed.Fits(statusFacts(status)) {
			result = append(result, foundStatus{url: local[index].URL, date: local[index].DisplayDate(), status: status})
		}
	}

	// Any other post is built only if it is on the requested page
	for _, post := range remote {

		result = append(result, foundStatus{
			url:  post.URL,
			date: post.Document.Published().Unix(),
			build: func(session data.Session) (object.Status, bool) {

				if status, err := statusForBookmarkURL(factory, session, auth, post.URL); err == nil {
					return status, true
				}

				// A mention can always be built from the copy in the inbox
				if post.IsMention {
					return inboxDocumentStatus(factory, session, auth, post.Document), true
				}

				return object.Status{}, false
			},
		})
	}

	return result, nil
}

// inboxDocumentStatus builds the Status of a post from the copy of it in the User's inbox
func inboxDocumentStatus(factory *service.Factory, session data.Session, auth model.Authorization, document streams.Document) object.Status {

	client := factory.ActivityStream().UserClient(auth.UserID)
	status := documentToStatus(document, accountForActor(client, factory, session, auth, model.DocumentAuthorURL(document), newAccountMemo()))

	applyRemoteReply(&status, client, factory, session, document)
	applyLinkCard(factory, session, &status)
	return status
}
