package model

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/tools/parse"
	"golang.org/x/text/unicode/norm"
)

// TextQuery is what a person typed into a search box, split into what to look for and what to avoid
type TextQuery struct {
	Index     string       // Every wanted word as it was typed, including those in phrases, to look up in an index
	words     []string     // Words that must each start a word in the text
	unindexed []string     // Those of the words that the index holds only whole, such as numbers
	phrases   []string     // Phrases that must appear whole, with their words in order
	excluded  []string     // Words and phrases that must not appear
	Filters   []TextFilter // Filters such as has:media, which each post is checked against
}

// plainQuotes turns the curly quotes and long dashes that phones type into the plain ones
var plainQuotes = strings.NewReplacer("“", `"`, "”", `"`, "„", `"`, "«", `"`, "»", `"`, "–", "-", "—", "-", "−", "-")

// ParseTextQuery splits a query into words, "quoted phrases", and -excluded words or phrases. A link
// has none of these, because it names one post.
func ParseTextQuery(query string) TextQuery {

	result := TextQuery{Index: query}

	// RULE: A link is looked up as it is, never taken apart
	if IsWebURL(query) {
		return result
	}

	// Read the query one term at a time
	wanted := make([]string, 0)

	for rest := strings.TrimSpace(plainQuotes.Replace(query)); rest != ""; rest = strings.TrimSpace(rest) {

		// A dash leaves out whatever follows it
		term, isExcluded := strings.CutPrefix(rest, "-")

		// A quote that is never closed is ignored, because the phrase is still being typed
		var isPhrase bool
		term, rest, isPhrase = cutTerm(term)

		// Filters such as has:media say what kind of post to find
		if !isPhrase {
			if filter, isFilter := parseTextFilter(term, isExcluded); isFilter {
				result.Filters = append(result.Filters, filter)
				continue
			}
		}

		switch phrase := joinWords(foldText(term)); {

		case phrase == "":

		case isExcluded:
			result.excluded = append(result.excluded, phrase)

		case isPhrase:
			result.phrases = append(result.phrases, phrase)
			wanted = append(wanted, strings.ReplaceAll(term, "#", " "))

		default:
			word := strings.TrimFunc(foldText(term), IsPunctuation)
			result.words = append(result.words, word)
			wanted = append(wanted, term)

			// The index holds numbers and other scripts only as whole words, but a search may type part of one
			if searchIndexSound(term) == "" && !strings.HasPrefix(term, "#") {
				result.unindexed = append(result.unindexed, word)
			}
		}
	}

	// The index looks for every word and phrase that is wanted
	result.Index = strings.Join(wanted, " ")
	return result
}

// cutTerm takes the first word or "quoted phrase" from the text, and returns it, the text that remains,
// and whether it was a phrase
func cutTerm(text string) (string, string, bool) {

	if quoted, found := strings.CutPrefix(text, `"`); found {
		if phrase, rest, closed := strings.Cut(quoted, `"`); closed {
			return phrase, rest, true
		}
	}

	if index := strings.IndexFunc(text, unicode.IsSpace); index >= 0 {
		return text[:index], text[index:], false
	}

	return text, "", false
}

// IsEmpty returns TRUE if the query names nothing to look for. Leaving words out is not enough.
func (query TextQuery) IsEmpty() bool {
	return !query.HasText() && len(query.Filters) == 0
}

// HasText returns TRUE if the query names words or phrases to look for
func (query TextQuery) HasText() bool {
	return len(query.words) > 0 || len(query.phrases) > 0
}

// IndexedWords returns the wanted hashtags, and the wanted words that have a sound. Allows checks the
// others, because the index holds those only whole.
func (query TextQuery) IndexedWords() string {

	result := make([]string, 0)

	for _, term := range strings.Fields(query.Index) {

		if strings.HasPrefix(term, "#") {
			result = append(result, term)
			continue
		}

		for _, word := range parse.Split(term) {
			if searchIndexSound(word) != "" {
				result = append(result, word)
			}
		}
	}

	return strings.Join(result, " ")
}

// IsFiltered returns TRUE if the query has any part that an index of words cannot check
func (query TextQuery) IsFiltered() bool {
	return len(query.unindexed) > 0 || len(query.phrases) > 0 || len(query.excluded) > 0 || len(query.Filters) > 0
}

// Allows returns TRUE if the text passes the words, phrases, and excluded words that an index of words cannot
// check. Filters are checked by Fits.
func (query TextQuery) Allows(text string) bool {

	if !query.IsFiltered() {
		return true
	}

	// Words with no sound must each start a word in the text
	text = foldText(text)

	for _, word := range query.unindexed {
		if !StartsWord(text, word) {
			return false
		}
	}

	// Every phrase must be there, and no excluded one
	text = joinWords(text)

	for _, phrase := range query.phrases {
		if !hasPhrase(text, phrase) {
			return false
		}
	}

	for _, phrase := range query.excluded {
		if hasPhrase(text, phrase) {
			return false
		}
	}

	// You shall pass
	return true
}

// Matches returns TRUE if the text has everything the query looks for, and nothing that it excludes
func (query TextQuery) Matches(text string) bool {

	if query.IsEmpty() {
		return false
	}

	folded := foldText(text)

	for _, word := range query.words {
		if !StartsWord(folded, word) {
			return false
		}
	}

	// All present and accounted for
	return query.Allows(text)
}

// hasPhrase returns TRUE if the phrase appears as whole words in the text. Both must come from joinWords.
func hasPhrase(text string, phrase string) bool {

	// RULE: These languages put no space between words, so there any position counts
	if first, _ := utf8.DecodeRuneInString(phrase); unicode.In(first, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar) {
		return strings.Contains(text, phrase)
	}

	return strings.Contains(" "+text+" ", " "+phrase+" ")
}

// joinWords returns the words of the text with one space between them, and no punctuation
func joinWords(text string) string {
	return strings.Join(strings.FieldsFunc(text, IsPunctuation), " ")
}

// IsPunctuation returns TRUE for a character that is no part of a word
func IsPunctuation(char rune) bool {
	return !unicode.IsLetter(char) && !unicode.IsNumber(char) && !unicode.IsMark(char)
}

// foldText lower-cases text and removes its accents, so that "jose" matches "José"
func foldText(text string) string {

	withoutAccents := strings.Map(func(char rune) rune {

		// RULE: Only accents are dropped. Other marks, such as those in Japanese, change the letter itself.
		if char >= 0x0300 && char <= 0x036F {
			return -1
		}

		// Phones type a curly apostrophe
		if char == '’' {
			return '\''
		}

		return unicode.ToLower(char)

	}, norm.NFD.String(text))

	// Put the letters that keep their marks back together
	return norm.NFC.String(withoutAccents)
}
