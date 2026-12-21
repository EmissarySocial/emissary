package mastodon

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/metaphone3"
	"golang.org/x/text/unicode/norm"
)

// searchQuery is what a person typed into a search box, split into what to look for and what to avoid
type searchQuery struct {
	index     string         // Every wanted word as it was typed, including those in phrases, to look up in an index
	words     []string       // Words that must each start a word in the text
	unindexed []string       // Those of the words that the index cannot hold, such as numbers
	phrases   []string       // Phrases that must appear whole, with their words in order
	excluded  []string       // Words and phrases that must not appear
	filters   []searchFilter // Filters such as has:media, which each post is checked against
}

// plainQuotes turns the curly quotes and long dashes that phones type into the plain ones
var plainQuotes = strings.NewReplacer("“", `"`, "”", `"`, "„", `"`, "«", `"`, "»", `"`, "–", "-", "—", "-", "−", "-")

// parseSearchQuery splits a query into words, "quoted phrases", and -excluded words or phrases. A link
// has none of these, because it names one post.
func parseSearchQuery(query string) searchQuery {

	result := searchQuery{index: query}

	// RULE: A link is looked up as it is, never taken apart
	if webURL(query) {
		return result
	}

	// Read the query one term at a time
	wanted := make([]string, 0)
	encoder := metaphone3.Encoder{}

	for rest := strings.TrimSpace(plainQuotes.Replace(query)); rest != ""; rest = strings.TrimSpace(rest) {

		// A dash leaves out whatever follows it
		term, isExcluded := strings.CutPrefix(rest, "-")

		// A quote that is never closed is ignored, because the phrase is still being typed
		var isPhrase bool
		term, rest, isPhrase = cutTerm(term)

		// Filters such as has:media say what kind of post to find
		if !isPhrase {
			if filter, isFilter := parseSearchFilter(term, isExcluded); isFilter {
				result.filters = append(result.filters, filter)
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
			word := strings.TrimFunc(foldText(term), isPunctuation)
			result.words = append(result.words, word)
			wanted = append(wanted, term)

			// The index holds the sound of each English word, and nothing for numbers or other scripts
			if sound, _ := encoder.Encode(term); sound == "" && !strings.HasPrefix(term, "#") {
				result.unindexed = append(result.unindexed, word)
			}
		}
	}

	// The index looks for every word and phrase that is wanted
	result.index = strings.Join(wanted, " ")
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

// isEmpty returns TRUE if the query names nothing to look for. Leaving words out is not enough.
func (query searchQuery) isEmpty() bool {
	return !query.hasText() && len(query.filters) == 0
}

// hasText returns TRUE if the query names words or phrases to look for
func (query searchQuery) hasText() bool {
	return len(query.words) > 0 || len(query.phrases) > 0
}

// isFiltered returns TRUE if the query has any part that an index of words cannot check
func (query searchQuery) isFiltered() bool {
	return len(query.unindexed) > 0 || len(query.phrases) > 0 || len(query.excluded) > 0 || len(query.filters) > 0
}

// allows returns TRUE if the text passes the words, phrases, and excluded words that an index of words cannot
// check. Filters are checked by fits.
func (query searchQuery) allows(text string) bool {

	if !query.isFiltered() {
		return true
	}

	// Words with no sound in the index must each start a word in the text
	text = foldText(text)

	for _, word := range query.unindexed {
		if !startsWord(text, word) {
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

// matches returns TRUE if the text has everything the query looks for, and nothing that it excludes
func (query searchQuery) matches(text string) bool {

	if query.isEmpty() {
		return false
	}

	folded := foldText(text)

	for _, word := range query.words {
		if !startsWord(folded, word) {
			return false
		}
	}

	// All present and accounted for
	return query.allows(text)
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
	return strings.Join(strings.FieldsFunc(text, isPunctuation), " ")
}

// isPunctuation returns TRUE for a character that is no part of a word
func isPunctuation(char rune) bool {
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
