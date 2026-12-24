package mastodon

import (
	"slices"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
)

// searchBios finds people by the words in their bio, among those who asked to be found. It leaves out
// the people in found.
func searchBios(factory *service.Factory, session data.Session, auth model.Authorization, query string, found []model.PersonLink) ([]model.PersonLink, error) {

	const location = "handler.mastodon.searchBios"

	parsed := model.ParseTextQuery(query)

	// RULE: A handle or a link names one person, so it is not looked for in bios
	if !parsed.HasText() || strings.Contains(query, "@") {
		return []model.PersonLink{}, nil
	}

	// The database compares letters as they were typed, accents included
	typed := strings.FieldsFunc(parsed.Index, model.IsPunctuation)
	matches := func(bio string) bool { return parsed.Matches(convert.PlainText(bio)) }

	// Search the people on this server first
	people, err := searchUserBios(factory, session, typed, matches)

	if err != nil {
		return nil, derp.Wrap(err, location, "Searching users", query)
	}

	// RULE: An anonymous caller sees only the people on this server
	if auth.IsAuthenticated() {

		saved, err := factory.ActivityStream().SearchActorBios(typed, matches, accountSearchScan)

		// Without the cache, the people on this server are still worth showing
		if err != nil {
			derp.Report(derp.Wrap(err, location, "Searching the cache"))
		}

		// RULE: A saved copy of a local profile is skipped, because it may have been hidden since
		for _, person := range saved {
			if !isLocalProfile(factory, person.ProfileURL) {
				people = append(people, person)
			}
		}
	}

	// RULE: Nobody is listed twice
	seen := make(map[string]bool, len(found)+len(people))

	for _, person := range found {
		seen[person.ProfileURL] = true
	}

	people = slices.DeleteFunc(people, func(person model.PersonLink) bool {
		repeated := seen[person.ProfileURL] || person.ProfileURL == ""
		seen[person.ProfileURL] = true
		return repeated
	})

	// RULE: People the caller blocks are left out
	result, err := withoutBlocked(factory, session, auth, people)

	if err != nil {
		return nil, derp.Wrap(err, location, "Checking rules", query)
	}

	// Long walks on the beach
	return result, nil
}

// searchUserBios finds people on this server by their bio, if their profile is public and searchable
func searchUserBios(factory *service.Factory, session data.Session, words []string, matches func(string) bool) ([]model.PersonLink, error) {

	// Look for every typed word in public bios
	criteria := exp.And(exp.Equal("isPublic", true))

	for _, word := range words {
		criteria = exp.And(criteria, exp.Contains("statusMessage", word))
	}

	users, err := factory.User().Query(session, criteria, option.MaxRows(accountSearchScan))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchUserBios", "Querying users")
	}

	// List the ones whose bio matches word for word
	result := make([]model.PersonLink, 0, len(users))

	for index := range users {

		// RULE: A User who opted out of search is not found by what their bio says
		if !users[index].IsSearchable() || !matches(users[index].StatusMessage) {
			continue
		}

		result = append(result, model.PersonLink{
			Name:       users[index].DisplayName,
			Username:   users[index].Username,
			ProfileURL: users[index].ActivityPubURL(),
		})
	}

	// Tell me about yourself
	return result, nil
}
