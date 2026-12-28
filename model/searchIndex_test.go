package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSearchIndexTokens covers words with a sound, words without one, and punctuation
func TestSearchIndexTokens(t *testing.T) {

	for text, want := range map[string][]string{
		"":                {},
		"& — 🎉":           {},
		"red apple":       {"RT", "APL"},
		"Colour color":    {"KLR", "KLR"},
		"Plans for 2026.": {"PLNS", "FR", "=2026"},
		"$100, 1.5":       {"=100", "=1.5"},
		"0 the":           {"=0", "0"},
		"ПРИВЕТ, мир!":    {"=привет", "=мир"},
		"雪 #ふる":           {"=雪", "=ふる"},
	} {
		require.Equal(t, want, SearchIndexTokens(text), "text %q", text)
	}
}

// TestTextQuery_IndexedWords confirms that only words the index can match are looked up in it
func TestTextQuery_IndexedWords(t *testing.T) {

	for query, want := range map[string]string{
		"soup":              "soup",
		"soup 2026":         "soup",
		"2026":              "",
		"雪子":                "",
		"#2026 soup":        "#2026 soup",
		`"soup, 2026" salt`: "soup salt",
		"soup -salt":        "soup",
	} {
		require.Equal(t, want, ParseTextQuery(query).IndexedWords(), "query %q", query)
	}
}
