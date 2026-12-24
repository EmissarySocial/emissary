package mastodon

import (
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/toot/object"
)

// statusFacts returns what filters check about a post that is already a Mastodon status
func statusFacts(status object.Status) model.PostFacts {

	facts := model.PostFacts{
		Author:    status.Account.URL,
		Language:  status.Language,
		Poll:      status.Poll != nil,
		Link:      status.Card != nil || model.HasWebLink(status.Content),
		Reply:     status.InReplyToID != "",
		Sensitive: status.Sensitive,
	}

	facts.Date, _ = time.Parse(time.RFC3339, status.CreatedAt)

	for _, media := range status.MediaAttachments {
		facts.Media = append(facts.Media, media.Type)
	}

	return facts
}

// resolveSearchAuthors finds the profile each from filter names: "me", or a person by their handle.
// A handle nobody has is left with no profile, so that it finds no posts.
func resolveSearchAuthors(factory *service.Factory, session data.Session, auth model.Authorization, query *model.TextQuery) {

	for index := range query.Filters {

		filter := &query.Filters[index]

		if filter.Name != "from" {
			continue
		}

		// RULE: Only a signed-in caller has a "me"
		if filter.Value == "me" {

			if user := model.NewUser(); auth.IsAuthenticated() && factory.User().LoadByID(session, auth.UserID, &user) == nil {
				filter.Authors = []string{user.ActivityPubURL()}
			}

			continue
		}

		// A person on this server may be named with or without the server
		handle := strings.TrimSuffix(filter.Value, "@"+strings.ToLower(factory.Hostname()))
		username, _, _ := strings.Cut(handle, "@")

		people, err := searchPeople(factory, session, auth, username, false)

		if err != nil {
			continue
		}

		for _, person := range people {
			if personHandle(factory, person) == handle {
				filter.Authors = append(filter.Authors, person.ProfileURL)
			}
		}
	}
}

// personHandle returns a person's handle in lower case, without the leading "@", and without the
// server for people on this one
func personHandle(factory *service.Factory, person model.PersonLink) string {

	handle := strings.ToLower(strings.TrimPrefix(person.Username, "@"))

	// Not that one, the other one
	return strings.TrimSuffix(handle, "@"+strings.ToLower(factory.Hostname()))
}
