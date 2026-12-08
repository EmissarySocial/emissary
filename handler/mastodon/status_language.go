package mastodon

import (
	"slices"
	"strings"

	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
)

// documentLanguage returns the two-letter language of a post, read from its contentMap, or "" if it names none
func documentLanguage(document streams.Document) string {

	// Read the languages the post offers its content in, in a steady order
	contentMap := document.Get(vocab.PropertyContentMap).Map()
	languages := make([]string, 0, len(contentMap))

	for language := range contentMap {
		if base := languageBase(language); base != "" && base != "und" {
			languages = append(languages, language)
		}
	}

	// RULE: A post that names no language has none to report
	if len(languages) == 0 {
		return ""
	}

	slices.Sort(languages)

	// Prefer the language whose text is the post's content, since a post may carry several.
	// Compare raw values, because String() strips the HTML that the map's values keep.
	content, _ := document.Get(vocab.PropertyContent).Value().(string) // a missing content matches nothing

	for _, language := range languages {
		if text, isString := contentMap[language].(string); isString && text == content {
			return languageBase(language)
		}
	}

	// Otherwise any of them will do
	return languageBase(languages[0])
}

// languageBase returns the lowercase base of a language tag, so "de-AT" becomes "de" ("und" means undetermined)
func languageBase(tag string) string {

	tag = strings.ToLower(strings.TrimSpace(tag))

	if index := strings.IndexAny(tag, "-_"); index >= 0 {
		return tag[:index]
	}

	return tag
}
