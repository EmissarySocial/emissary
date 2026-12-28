package mastodon

import (
	"context"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
)

// searchFediverse finds public posts from other servers that match the query, ready to build
func searchFediverse(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]foundStatus, error) {

	documents, err := factory.ActivityStream().SearchPublicPosts(ctx, session, auth.UserID, parsed)

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchFediverse", "Searching cached posts")
	}

	// Each one is built only if it is on the requested page
	result := make([]foundStatus, 0, len(documents))

	for _, document := range documents {

		url := document.ID()

		result = append(result, foundStatus{
			url:  url,
			date: document.Published().Unix(),
			build: func(session data.Session) (object.Status, bool) {
				status, err := statusForBookmarkURL(factory, session, auth, url)
				return status, err == nil
			},
		})
	}

	return result, nil
}
