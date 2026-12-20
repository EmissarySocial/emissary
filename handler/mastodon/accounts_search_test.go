package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestMatchPerson covers names, usernames, handles, and the middle of a word, which never matches
func TestMatchPerson(t *testing.T) {

	ann := model.PersonLink{Name: "Dr. Joanne Smith", Username: "@jsmith@remote.example"}
	yuki := model.PersonLink{Name: "山田雪子", Username: "yuki"}

	tests := []struct {
		name    string
		query   string
		person  model.PersonLink
		matches bool
		exact   bool
	}{
		{"start of the name", "dr", ann, true, false},
		{"a later word", "smi", ann, true, false},
		{"two words", "joanne sm", ann, true, false},
		{"any case", "JOANNE", ann, true, false},
		{"the middle of a word", "anne", ann, false, false},
		{"start of the username", "jsm", ann, true, false},
		{"whole username", "jsmith", ann, true, true},
		{"whole handle", "jsmith@remote.example", ann, true, true},
		{"part of the handle", "jsmith@rem", ann, true, false},
		{"whole name", "dr. joanne smith", ann, true, true},
		{"no match", "bob", ann, false, false},
		{"a name with no spaces", "雪子", yuki, true, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			matches, exact := matchPerson(test.query, test.person)
			require.Equal(t, test.matches, matches)
			require.Equal(t, test.exact, exact)
		})
	}
}

// TestRankPeople confirms exact matches lead, the given order is kept, and nobody is listed twice
func TestRankPeople(t *testing.T) {

	followed := model.PersonLink{Name: "Ann Followed", Username: "@af@a.example", ProfileURL: "https://a.example/af"}
	follower := model.PersonLink{Name: "Ann Follower", Username: "@fo@b.example", ProfileURL: "https://b.example/fo"}
	exact := model.PersonLink{Name: "Someone", Username: "@ann@c.example", ProfileURL: "https://c.example/ann"}
	other := model.PersonLink{Name: "Joanne", Username: "@jo@d.example", ProfileURL: "https://d.example/jo"}
	nowhere := model.PersonLink{Name: "Ann Nowhere", Username: "@an"}

	result := rankPeople("ann", []model.PersonLink{followed, follower, followed, other, nowhere, exact})
	require.Equal(t, []model.PersonLink{exact, followed, follower}, result)
}
