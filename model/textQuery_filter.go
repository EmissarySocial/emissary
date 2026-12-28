package model

import (
	"slices"
	"strings"
	"time"
)

// TextFilter is one filter typed into a search box, such as has:media or -is:reply
type TextFilter struct {
	Name    string    // from, has, is, language, before, after, or during
	Value   string    // What follows the colon, in lower case
	date    time.Time // The day named by before, after, or during
	Authors []string  // The profile addresses that from names, once looked up
	negate  bool      // TRUE if the filter started with a dash, which turns it around
}

// PostFacts are the parts of a post that filters check
type PostFacts struct {
	Author    string    // Address of the author's profile
	Date      time.Time // When the post was published
	Language  string    // Language code, if the post names one
	Media     []string  // Mastodon type of each attachment: image, gifv, video, or audio
	Poll      bool      // TRUE if the post is a poll
	Link      bool      // TRUE if the post links to a web page
	Reply     bool      // TRUE if the post replies to another
	Sensitive bool      // TRUE if the post is behind a content warning
}

// filterValues lists the values that each kind of filter accepts. Dates are checked on their own.
var filterValues = map[string][]string{
	"has": {"media", "image", "video", "audio", "poll", "link"},
	"is":  {"reply", "sensitive"},
}

// parseTextFilter reads a term such as has:media. It returns FALSE for anything else, and for a filter
// with a value it does not know, which is then searched for as a word.
func parseTextFilter(term string, negate bool) (TextFilter, bool) {

	name, value, found := strings.Cut(strings.ToLower(term), ":")

	if !found || value == "" {
		return TextFilter{}, false
	}

	switch filter := (TextFilter{Name: name, Value: value, negate: negate}); name {

	case "has", "is":
		return filter, slices.Contains(filterValues[name], value)

	case "from":
		filter.Value = strings.TrimPrefix(value, "@")
		return filter, filter.Value != ""

	case "language":
		filter.Value = LanguageBase(value)
		return filter, filter.Value != ""

	case "before", "after", "during":
		date, err := time.Parse(time.DateOnly, value)
		filter.date = date
		return filter, err == nil
	}

	return TextFilter{}, false
}

// Fits returns TRUE if the post passes every filter
func (query TextQuery) Fits(facts PostFacts) bool {

	for _, filter := range query.Filters {
		if filter.test(facts) == filter.negate {
			return false
		}
	}

	return true
}

// test returns TRUE if the post is what the filter asks for, before any dash turns it around
func (filter TextFilter) test(facts PostFacts) bool {

	switch filter.Name + ":" + filter.Value {
	case "has:media":
		return len(facts.Media) > 0
	case "has:image":
		return slices.Contains(facts.Media, "image")
	case "has:video":
		return slices.Contains(facts.Media, "video") || slices.Contains(facts.Media, "gifv")
	case "has:audio":
		return slices.Contains(facts.Media, "audio")
	case "has:poll":
		return facts.Poll
	case "has:link":
		return facts.Link
	case "is:reply":
		return facts.Reply
	case "is:sensitive":
		return facts.Sensitive
	}

	// RULE: Days begin and end at midnight UTC, since a search has no time zone
	switch filter.Name {
	case "from":
		return slices.Contains(filter.Authors, facts.Author)
	case "language":
		return LanguageBase(facts.Language) == filter.Value
	case "before":
		return facts.Date.Before(filter.date)
	case "after":
		return !facts.Date.Before(filter.date.AddDate(0, 0, 1))
	case "during":
		return !facts.Date.Before(filter.date) && facts.Date.Before(filter.date.AddDate(0, 0, 1))
	}

	// What's this, then?
	return false
}
