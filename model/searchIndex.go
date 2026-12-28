package model

import (
	"strings"

	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/dlclark/metaphone3"
)

// SearchIndexTokens returns the values that the search index holds for the words in the text
func SearchIndexTokens(text string) []string {

	words := parse.Split(text)
	result := make([]string, 0, len(words))

	for _, word := range words {
		if token := SearchIndexToken(word); token != "" {
			result = append(result, token)
		}
	}

	return result
}

// SearchIndexToken returns the value that the search index holds for one word: its sound, or the word
// itself after an "=" when it has none. Punctuation returns an empty string.
func SearchIndexToken(word string) string {

	// Words that sound alike share a token, so "color" finds "colour"
	if sound := searchIndexSound(word); sound != "" {
		return sound
	}

	// Numbers and other scripts have no sound, so they are kept as they are
	word = strings.TrimFunc(foldText(word), IsPunctuation)

	if word == "" {
		return ""
	}

	// RULE: The "=" keeps a word apart from the sounds, where "0" is how "the" begins
	return "=" + word
}

// searchIndexSound returns the sound of an English word, or an empty string for a word that has none
func searchIndexSound(word string) string {
	encoder := metaphone3.Encoder{}
	sound, _ := encoder.Encode(word)
	return sound
}
