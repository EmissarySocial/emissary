package model

import (
	"github.com/benpate/uri"
)

// ActorSummary is a record returned by the ActivityStream directory
type ActorSummary struct {
	ID                string `json:"id"                bson:"id"`
	Type              string `json:"type"              bson:"type"`
	Name              string `json:"name"              bson:"name"`
	PreferredUsername string `json:"preferredUsername" bson:"preferredUsername"`
	URL               string `json:"url,omitempty"     bson:"url,omitempty"` // The page the Actor calls home, such as a feed's website
	Icon              string `json:"icon"              bson:"icon"`
}

// UsernameOrID returns how a person sees an Actor addressed: its @username@host handle,
// else the page it calls home, else its ID
func (actor ActorSummary) UsernameOrID() string {

	if actor.PreferredUsername != "" {
		return "@" + actor.PreferredUsername + "@" + uri.Hostname(actor.ID)
	}

	// An actor with no handle, such as an RSS feed, is best named by the page it calls home
	if actor.URL != "" {
		return actor.URL
	}

	return actor.ID
}

// Username is a shorter alias for PreferredUsername
func (actor ActorSummary) Username() string {
	return actor.PreferredUsername
}
