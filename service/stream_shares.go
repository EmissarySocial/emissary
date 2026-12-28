package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// QuerySharesByUser returns the published Streams in which a User shares a web page, oldest first.
// It finds a share before the outbox task has written it to the ActivityStream cache.
func (service *Stream) QuerySharesByUser(session data.Session, userID primitive.ObjectID, sharedURL string) ([]model.Stream, error) {

	const location = "service.Stream.QuerySharesByUser"

	// RULE: An empty address shares nothing, and a zero ID is no one
	if (sharedURL == "") || userID.IsZero() {
		return make([]model.Stream, 0), nil
	}

	criteria := exp.Equal("attributedTo.userId", userID).
		AndEqual("sharedUrl", sharedURL).
		AndEqual("isOutbox", true)

	result, err := service.Query(session, criteria, option.SortAsc("publishDate"))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying shares", userID, sharedURL)
	}

	return result, nil
}
