package mastodon

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot/object"
)

// accountSearchScan is the most records read from each place that people are searched for
const accountSearchScan = 200

// searchPeople finds people by name or username, best matches first. With following, only people the
// caller follows are searched.
func searchPeople(factory *service.Factory, session data.Session, auth model.Authorization, query string, following bool) ([]model.PersonLink, error) {

	const location = "handler.mastodon.searchPeople"

	sources := []func(*service.Factory, data.Session, model.Authorization, string) ([]model.PersonLink, error){}

	// RULE: An anonymous caller follows nobody, and sees only the people on this server
	if auth.IsAuthenticated() {
		sources = append(sources, searchFollowing)
	}

	if auth.IsAuthenticated() && !following {
		sources = append(sources, searchFollowers)
	}

	if !following {
		sources = append(sources, searchUsers)
	}

	if auth.IsAuthenticated() && !following {
		sources = append(sources, searchSavedProfiles)
	}

	// Collect people from each place, closest to the caller first
	people := []model.PersonLink{}

	for _, source := range sources {

		found, err := source(factory, session, auth, query)

		if err != nil {
			return nil, derp.Wrap(err, location, "Searching people", query)
		}

		people = append(people, found...)
	}

	// RULE: People the caller blocks are left out
	result, err := withoutBlocked(factory, session, auth, rankPeople(query, people))

	if err != nil {
		return nil, derp.Wrap(err, location, "Checking rules", query)
	}

	// Found some friends
	return result, nil
}

// searchFollowing finds people the caller follows
func searchFollowing(factory *service.Factory, session data.Session, auth model.Authorization, query string) ([]model.PersonLink, error) {

	return scanPeople(func(exact bool) ([]model.PersonLink, error) {

		criteria := exp.Equal("userId", auth.UserID).And(personCriteria("username", "label", query, exact))
		records, err := factory.Following().Query(session, criteria, option.MaxRows(accountSearchScan))

		if err != nil {
			return nil, derp.Wrap(err, "handler.mastodon.searchFollowing", "Querying followings", query)
		}

		result := make([]model.PersonLink, 0, len(records))

		for _, following := range records {
			result = append(result, model.PersonLink{
				Name:       following.Label,
				Username:   following.Username,
				ProfileURL: following.ProfileURL,
				IconURL:    following.IconURL,
			})
		}

		return result, nil
	})
}

// searchFollowers finds people who follow the caller
func searchFollowers(factory *service.Factory, session data.Session, auth model.Authorization, query string) ([]model.PersonLink, error) {

	return scanPeople(func(exact bool) ([]model.PersonLink, error) {

		criteria := exp.And(personCriteria("actor.username", "actor.name", query, exact))
		records, err := factory.Follower().QueryProfilesByUser(session, auth.UserID, criteria, accountSearchScan)

		if err != nil {
			return nil, derp.Wrap(err, "handler.mastodon.searchFollowers", "Querying followers", query)
		}

		result := make([]model.PersonLink, 0, len(records))

		for _, follower := range records {
			result = append(result, follower.Actor)
		}

		return result, nil
	})
}

// searchUsers finds people on this server whose profile is public
func searchUsers(factory *service.Factory, session data.Session, _ model.Authorization, query string) ([]model.PersonLink, error) {

	return scanPeople(func(exact bool) ([]model.PersonLink, error) {

		criteria := exp.Equal("isPublic", true).And(personCriteria("username", "displayName", query, exact))
		users, err := factory.User().Query(session, criteria, option.MaxRows(accountSearchScan))

		if err != nil {
			return nil, derp.Wrap(err, "handler.mastodon.searchUsers", "Querying users", query)
		}

		result := make([]model.PersonLink, 0, len(users))

		for index := range users {
			result = append(result, model.PersonLink{
				Name:       users[index].DisplayName,
				Username:   users[index].Username,
				ProfileURL: users[index].ActivityPubURL(),
			})
		}

		return result, nil
	})
}

// searchSavedProfiles finds people on other servers whose profiles are in the cache
func searchSavedProfiles(factory *service.Factory, _ data.Session, _ model.Authorization, query string) ([]model.PersonLink, error) {

	username, _, _ := strings.Cut(query, "@")

	people, err := scanPeople(func(exact bool) ([]model.PersonLink, error) {
		return factory.ActivityStream().SearchActors(query, username, exact, accountSearchScan)
	})

	// Without the cache, the people found elsewhere are still worth showing
	if err != nil {
		derp.Report(derp.Wrap(err, "handler.mastodon.searchSavedProfiles", "Searching the cache"))
		return nil, nil
	}

	// RULE: A saved copy of a local profile is skipped, because it may have been hidden since
	return slices.DeleteFunc(people, func(person model.PersonLink) bool {
		return isLocalProfile(factory, person.ProfileURL)
	}), nil
}

// scanPeople reads one place that people are searched for. When there are more matches than it may read,
// the exact ones are read again on their own, so that none is cut off.
func scanPeople(read func(exact bool) ([]model.PersonLink, error)) ([]model.PersonLink, error) {

	people, err := read(false)

	if err != nil || len(people) < accountSearchScan {
		return people, err
	}

	// There can be only one (hundred)
	exact, err := read(true)
	return append(exact, people...), err
}

// personCriteria matches people whose username starts with the query, or whose name contains it. With
// exact, only a whole username, handle or name matches.
func personCriteria(usernameField string, nameField string, query string, exact bool) exp.Expression {

	// RULE: A username is stored with or without its leading "@", so look for both
	if !exact {
		return exp.Or(
			exp.BeginsWith(usernameField, query),
			exp.BeginsWith(usernameField, "@"+query),
			exp.Contains(nameField, query),
		)
	}

	// Equal would miss a difference in case.  Text that both starts and ends with the query is close
	// enough to whole, because rankPeople makes the final decision.
	whole := func(field string, value string) exp.Expression {
		return exp.And(exp.BeginsWith(field, value), exp.EndsWith(field, value))
	}

	return exp.Or(
		whole(usernameField, query),
		whole(usernameField, "@"+query),
		exp.BeginsWith(usernameField, query+"@"),
		exp.BeginsWith(usernameField, "@"+query+"@"),
		whole(nameField, query),
	)
}

// rankPeople keeps the people who match the query, exact matches first and otherwise in the order
// given. Nobody is listed twice.
func rankPeople(query string, people []model.PersonLink) []model.PersonLink {

	exact, partial := []model.PersonLink{}, []model.PersonLink{}
	seen := map[string]bool{}

	for _, person := range people {

		matches, isExact := matchPerson(query, person)

		if !matches || person.ProfileURL == "" || seen[person.ProfileURL] {
			continue
		}

		seen[person.ProfileURL] = true

		if isExact {
			exact = append(exact, person)
		} else {
			partial = append(partial, person)
		}
	}

	return append(exact, partial...)
}

// matchPerson returns TRUE if the query starts a person's username or a word in their name, and
// whether it is the whole of either one
func matchPerson(query string, person model.PersonLink) (bool, bool) {

	query = strings.ToLower(query)
	name := strings.ToLower(strings.TrimSpace(person.Name))
	handle := strings.ToLower(strings.TrimPrefix(person.Username, "@"))
	username, _, _ := strings.Cut(handle, "@")

	if query == handle || query == username || query == name {
		return true, true
	}

	return strings.HasPrefix(handle, query) || startsWord(name, query), false
}

// startsWord returns TRUE if the query appears in the text at the start of a word
func startsWord(text string, query string) bool {

	if query == "" {
		return false
	}

	// RULE: Languages such as Japanese put no space between words, so there any position counts
	if first, _ := utf8.DecodeRuneInString(query); first > unicode.MaxLatin1 {
		return strings.Contains(text, query)
	}

	for offset := 0; ; {

		index := strings.Index(text[offset:], query)

		if index < 0 {
			return false
		}

		// A letter or digit just before it means that this is the middle of a word
		position := offset + index
		before, _ := utf8.DecodeLastRuneInString(text[:position])

		if position == 0 || (!unicode.IsLetter(before) && !unicode.IsDigit(before)) {
			return true
		}

		offset = position + len(query)
	}
}

// withoutBlocked removes the people that the caller, or this server, blocks
func withoutBlocked(factory *service.Factory, session data.Session, auth model.Authorization, people []model.PersonLink) ([]model.PersonLink, error) {

	if len(people) == 0 {
		return people, nil
	}

	// Read the rules about everyone at once
	keys := []string{}

	for _, person := range people {
		keys = append(keys, model.ActorMatchKeys(person.ProfileURL)...)
	}

	rules, err := factory.Rule().QueryByMatchKeys(session, auth.UserID, keys)

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.withoutBlocked", "Querying rules")
	}

	now := time.Now().Unix()

	return slices.DeleteFunc(people, func(person model.PersonLink) bool {
		return model.NewRuleDispositionForKeys(model.ActorMatchKeys(person.ProfileURL), rules, now).IsBlocked()
	}), nil
}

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
