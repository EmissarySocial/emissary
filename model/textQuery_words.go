package model

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// StartsWord returns TRUE if the query appears in the text at the start of a word
func StartsWord(text string, query string) bool {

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
		if before, _ := utf8.DecodeLastRuneInString(text[:position]); position == 0 || (!unicode.IsLetter(before) && !unicode.IsDigit(before)) {
			return true
		}

		offset = position + len(query)
	}
}

// LanguageBase returns the lowercase base of a language tag, so "de-AT" becomes "de" ("und" means undetermined)
func LanguageBase(tag string) string {

	tag = strings.ToLower(strings.TrimSpace(tag))

	if index := strings.IndexAny(tag, "-_"); index >= 0 {
		return tag[:index]
	}

	return tag
}
