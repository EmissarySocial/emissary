package mastodon

import (
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/toot/object"
)

// personAccount builds the account for a person found by a search, in full when they are on this server
func personAccount(factory *service.Factory, session data.Session, auth model.Authorization, person model.PersonLink) object.Account {

	if isLocalProfile(factory, person.ProfileURL) {

		// RULE: A hidden profile shows only what the caller's own records already say
		if user, err := loadUserByAccountID(factory, session, person.ProfileURL); err == nil && user.IsPublic {
			return tootUser(factory, session, auth, &user)
		}
	}

	return person.Toot(factory.Host())
}

// isLocalProfile returns TRUE if a profile address is on this server
func isLocalProfile(factory *service.Factory, profileURL string) bool {
	return strings.HasPrefix(profileURL, factory.Host()+"/")
}
