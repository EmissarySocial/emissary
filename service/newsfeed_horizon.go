package service

import (
	"time"

	"github.com/EmissarySocial/hannibal/streams"
)

// NewsItemPollHorizon is the age past which a polled post is not added to a newsfeed
const NewsItemPollHorizon = 90 * 24 * time.Hour

// IsPastPollHorizon returns TRUE if a polled document was published more than NewsItemPollHorizon
// before the provided time.  An undated document is not past the horizon.
func IsPastPollHorizon(document streams.Document, now time.Time) bool {

	published := document.Published()

	// RULE: An undated document has no age to judge
	if published.IsZero() {
		return false
	}

	return published.Before(now.Add(-NewsItemPollHorizon))
}
