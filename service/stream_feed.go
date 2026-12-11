package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// QueryPublicOutbox returns the Streams that a User sent to followers and that anyone may view,
// newest first. It is the same for every caller, because feeds are public.
func (service *Stream) QueryPublicOutbox(session data.Session, userID primitive.ObjectID, options ...option.Option) ([]model.Stream, error) {

	const location = "service.Stream.QueryPublicOutbox"

	// RULE: An unset author would match every Stream without one
	if userID.IsZero() {
		return nil, derp.BadRequest(location, "UserID must not be empty")
	}

	// Sort by the index's own key, so that idx_Stream_OutboxByAuthor serves the whole query
	options = append(options, option.SortDesc("createDate"))

	result, err := service.Query(session, publicOutboxCriteria(userID), options...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying public outbox", userID.Hex())
	}

	return result, nil
}

// publicOutboxCriteria selects the Streams attributed to a User, in the outbox, that the anonymous group may view
func publicOutboxCriteria(userID primitive.ObjectID) exp.Expression {

	// RULE: "isOutbox" names the partial filter of idx_Stream_OutboxByAuthor, or MongoDB cannot use it
	return exp.Equal("attributedTo.userId", userID).
		AndEqual("isOutbox", true).
		AndEqual("defaultAllow", model.MagicGroupIDAnonymous)
}
