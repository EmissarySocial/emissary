package service

import (
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ResolveAuthors finds the profile each from filter names: "me", or a person by their handle.
// A handle nobody has is left with no profile, so that it finds no posts.
func (service *User) ResolveAuthors(session data.Session, userID primitive.ObjectID, query *model.TextQuery) {

	for index := range query.Filters {

		filter := &query.Filters[index]

		if filter.Name != "from" {
			continue
		}

		// RULE: Only a signed-in User has a "me"
		if filter.Value == "me" {

			if user := model.NewUser(); !userID.IsZero() && service.LoadByID(session, userID, &user) == nil {
				filter.Authors = []string{user.ActivityPubURL()}
			}

			continue
		}

		// A person on this server may be named with or without the server
		handle := strings.TrimSuffix(filter.Value, "@"+strings.ToLower(service.hostname))
		username, _, _ := strings.Cut(handle, "@")

		people, err := service.SearchPeople(session, userID, username, false)

		if err != nil {
			continue
		}

		for _, person := range people {
			if service.personHandle(person) == handle {
				filter.Authors = append(filter.Authors, person.ProfileURL)
			}
		}
	}
}

// personHandle returns a person's handle in lower case, without the leading "@", and without the
// server for people on this one
func (service *User) personHandle(person model.PersonLink) string {

	handle := strings.ToLower(strings.TrimPrefix(person.Username, "@"))

	// Not that one, the other one
	return strings.TrimSuffix(handle, "@"+strings.ToLower(service.hostname))
}
