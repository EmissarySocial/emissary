package mastodon

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/toot/object"
)

// searchFilter is one filter typed into a search box, such as has:media or -is:reply
type searchFilter struct {
	name    string    // from, has, is, language, before, after, or during
	value   string    // What follows the colon, in lower case
	date    time.Time // The day named by before, after, or during
	authors []string  // The profile addresses that from names, once looked up
	negate  bool      // TRUE if the filter started with a dash, which turns it around
}

// postFacts are the parts of a post that filters check
type postFacts struct {
	author    string    // Address of the author's profile
	date      time.Time // When the post was published
	language  string    // Language code, if the post names one
	media     []string  // Mastodon type of each attachment: image, gifv, video, or audio
	poll      bool      // TRUE if the post is a poll
	link      bool      // TRUE if the post links to a web page
	reply     bool      // TRUE if the post replies to another
	sensitive bool      // TRUE if the post is behind a content warning
}

// filterValues lists the values that each kind of filter accepts. Dates are checked on their own.
var filterValues = map[string][]string{
	"has": {"media", "image", "video", "audio", "poll", "link"},
	"is":  {"reply", "sensitive"},
}

// parseSearchFilter reads a term such as has:media. It returns FALSE for anything else, and for a filter
// with a value it does not know, which is then searched for as a word.
func parseSearchFilter(term string, negate bool) (searchFilter, bool) {

	name, value, found := strings.Cut(strings.ToLower(term), ":")

	if !found || value == "" {
		return searchFilter{}, false
	}

	switch filter := (searchFilter{name: name, value: value, negate: negate}); name {

	case "has", "is":
		return filter, slices.Contains(filterValues[name], value)

	case "from":
		filter.value = strings.TrimPrefix(value, "@")
		return filter, filter.value != ""

	case "language":
		filter.value = languageBase(value)
		return filter, filter.value != ""

	case "before", "after", "during":
		date, err := time.Parse(time.DateOnly, value)
		filter.date = date
		return filter, err == nil
	}

	return searchFilter{}, false
}

// fits returns TRUE if the post passes every filter
func (query searchQuery) fits(facts postFacts) bool {

	for _, filter := range query.filters {
		if filter.test(facts) == filter.negate {
			return false
		}
	}

	return true
}

// test returns TRUE if the post is what the filter asks for, before any dash turns it around
func (filter searchFilter) test(facts postFacts) bool {

	switch filter.name + ":" + filter.value {
	case "has:media":
		return len(facts.media) > 0
	case "has:image":
		return slices.Contains(facts.media, "image")
	case "has:video":
		return slices.Contains(facts.media, "video") || slices.Contains(facts.media, "gifv")
	case "has:audio":
		return slices.Contains(facts.media, "audio")
	case "has:poll":
		return facts.poll
	case "has:link":
		return facts.link
	case "is:reply":
		return facts.reply
	case "is:sensitive":
		return facts.sensitive
	}

	// RULE: Days begin and end at midnight UTC, since a search has no time zone
	switch filter.name {
	case "from":
		return slices.Contains(filter.authors, facts.author)
	case "language":
		return languageBase(facts.language) == filter.value
	case "before":
		return facts.date.Before(filter.date)
	case "after":
		return !facts.date.Before(filter.date.AddDate(0, 0, 1))
	case "during":
		return !facts.date.Before(filter.date) && facts.date.Before(filter.date.AddDate(0, 0, 1))
	}

	// What's this, then?
	return false
}

// statusFacts returns what filters check about a post that is already a Mastodon status
func statusFacts(status object.Status) postFacts {

	facts := postFacts{
		author:    status.Account.URL,
		language:  status.Language,
		poll:      status.Poll != nil,
		link:      status.Card != nil || hasWebLink(status.Content),
		reply:     status.InReplyToID != "",
		sensitive: status.Sensitive,
	}

	facts.date, _ = time.Parse(time.RFC3339, status.CreatedAt)

	for _, media := range status.MediaAttachments {
		facts.media = append(facts.media, media.Type)
	}

	return facts
}

// webLink matches each link in a post, with the attributes that say what kind it is
var webLink = regexp.MustCompile(`(?i)<a\s[^>]*>`)

// hasWebLink returns TRUE if the HTML links to a web page. Mentions and hashtags are links too, but not
// to web pages.
func hasWebLink(html string) bool {

	for _, link := range webLink.FindAllString(html, -1) {

		if lower := strings.ToLower(link); strings.Contains(lower, "href=") && !strings.Contains(lower, "mention") && !strings.Contains(lower, "hashtag") {
			return true
		}
	}

	return false
}

// resolveSearchAuthors finds the profile each from filter names: "me", or a person by their handle.
// A handle nobody has is left with no profile, so that it finds no posts.
func resolveSearchAuthors(factory *service.Factory, session data.Session, auth model.Authorization, query *searchQuery) {

	for index := range query.filters {

		filter := &query.filters[index]

		if filter.name != "from" {
			continue
		}

		// RULE: Only a signed-in caller has a "me"
		if filter.value == "me" {

			if user := model.NewUser(); auth.IsAuthenticated() && factory.User().LoadByID(session, auth.UserID, &user) == nil {
				filter.authors = []string{user.ActivityPubURL()}
			}

			continue
		}

		// A person on this server may be named with or without the server
		handle := strings.TrimSuffix(filter.value, "@"+strings.ToLower(factory.Hostname()))
		username, _, _ := strings.Cut(handle, "@")

		people, err := searchPeople(factory, session, auth, username, false)

		if err != nil {
			continue
		}

		for _, person := range people {
			if personHandle(factory, person) == handle {
				filter.authors = append(filter.authors, person.ProfileURL)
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
