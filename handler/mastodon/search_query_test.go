package mastodon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseSearchQuery confirms how each kind of query is split
func TestParseSearchQuery(t *testing.T) {

	tests := []struct {
		query    string
		expected searchQuery
	}{
		{"", searchQuery{}},
		{"!!! - \"\"", searchQuery{}},
		{"  Two   words ", searchQuery{index: "Two words", words: []string{"two", "words"}}},
		{"#photo José", searchQuery{index: "#photo José", words: []string{"photo", "jose"}}},
		{`"Fresh, Bread" butter`, searchQuery{index: "Fresh, Bread butter", words: []string{"butter"}, phrases: []string{"fresh bread"}}},
		{"“Fresh Bread”", searchQuery{index: "Fresh Bread", phrases: []string{"fresh bread"}}},
		{"bread -garlic", searchQuery{index: "bread", words: []string{"bread"}, excluded: []string{"garlic"}}},
		{"bread —garlic", searchQuery{index: "bread", words: []string{"bread"}, excluded: []string{"garlic"}}},
		{`bread -"garlic butter" -#onion`, searchQuery{index: "bread", words: []string{"bread"}, excluded: []string{"garlic butter", "onion"}}},
		{"-garlic", searchQuery{excluded: []string{"garlic"}}},
		{"well-known", searchQuery{index: "well-known", words: []string{"well-known"}}},
		{"don’t", searchQuery{index: "don’t", words: []string{"don't"}}},
		{"party 2026", searchQuery{index: "party 2026", words: []string{"party", "2026"}, unindexed: []string{"2026"}}},
		{"写真", searchQuery{index: "写真", words: []string{"写真"}, unindexed: []string{"写真"}}},
		{`"still typ`, searchQuery{index: `"still typ`, words: []string{"still", "typ"}}},
		{"https://remote.example/notes/1", searchQuery{index: "https://remote.example/notes/1"}},
	}

	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			require.Equal(t, test.expected, parseSearchQuery(test.query))
		})
	}
}

// TestSearchQuery_Matches confirms which text a query finds
func TestSearchQuery_Matches(t *testing.T) {

	const text = "José, I don't love fresh bread! It's #Photography of 2026. 京都の写真が好き. Который час"

	tests := []struct {
		name     string
		query    string
		expected bool
	}{
		{"start of a word", "photo", true},
		{"the middle of a word", "graphy", false},
		{"every word, in any order", "photo jose", true},
		{"one word missing", "photo zebra", false},
		{"a number", "2026", true},
		{"another number", "2025", false},
		{"a phrase", `"fresh bread"`, true},
		{"a phrase, past its punctuation", `"bread its"`, false},
		{"a phrase, across punctuation", `"fresh bread it's"`, true},
		{"a phrase in the wrong order", `"bread fresh"`, false},
		{"a phrase that ends inside a word", `"fresh bre"`, false},
		{"a phrase and a word", `"fresh bread" zebra`, false},
		{"one whole word", `"photo"`, false},
		{"a phrase without spaces", `"写真"`, true},
		{"an excluded word", "jose -bread", false},
		{"an excluded word that is absent", "jose -garlic", true},
		{"an excluded word that only starts a word", "jose -photo", true},
		{"an excluded word inside another", "jose -кот", true},
		{"an excluded phrase", `jose -"fresh bread"`, false},
		{"an excluded phrase in another order", `jose -"bread fresh"`, true},
		{"only an excluded word", "-garlic", false},
		{"a different letter, not an accent", "か", false},
		{"no words", "!!!", false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.expected, parseSearchQuery(test.query).matches(text))
		})
	}
}
