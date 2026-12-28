package service

import (
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// BlockedProfiles reports which of the profile URLs the User, or this server, blocks. Any that are
// not blocked are left out.
func (service *Rule) BlockedProfiles(session data.Session, userID primitive.ObjectID, profileURLs []string) (map[string]bool, error) {

	result := make(map[string]bool)

	if len(profileURLs) == 0 {
		return result, nil
	}

	// Read the rules about everyone at once
	keys := make([]string, 0, len(profileURLs))

	for _, profileURL := range profileURLs {
		keys = append(keys, model.ActorMatchKeys(profileURL)...)
	}

	rules, err := service.QueryByMatchKeys(session, userID, keys)

	if err != nil {
		return nil, derp.Wrap(err, "service.Rule.BlockedProfiles", "Querying rules")
	}

	// List the ones that are blocked
	now := time.Now().Unix()

	for _, profileURL := range profileURLs {
		if model.NewRuleDispositionForKeys(model.ActorMatchKeys(profileURL), rules, now).IsBlocked() {
			result[profileURL] = true
		}
	}

	// None shall pass
	return result, nil
}
