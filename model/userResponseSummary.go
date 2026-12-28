package model

import "github.com/EmissarySocial/hannibal/vocab"

// UserResponseSummary is a summary object of the User's response(s) to a particular ActivityStream
type UserResponseSummary struct {
	Announce bool `json:"announce"`
	Like     bool `json:"like"`
	Dislike  bool `json:"dislike"`
}

// NewUserResponseSummary returns a fully initialized UserResponseSummary
func NewUserResponseSummary() UserResponseSummary {
	return UserResponseSummary{}
}

// SetResponse records whether the User has made the provided kind of response
func (summary *UserResponseSummary) SetResponse(responseType string, value bool) {
	switch responseType {

	case vocab.ActivityTypeAnnounce:
		summary.Announce = value

	case vocab.ActivityTypeLike:
		summary.Like = value

	case vocab.ActivityTypeDislike:
		summary.Dislike = value
	}
}
