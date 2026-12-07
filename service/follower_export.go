package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ExportCollection returns the IDs of every Follower to include in a User's data export
func (service *Follower) ExportCollection(session data.Session, userID primitive.ObjectID) ([]model.IDOnly, error) {

	// The owner field is `parentId`, which Stream and Search Followers use too,
	// so the `type` discriminator is what keeps them out of a User's export.
	criteria := exp.Equal("parentId", userID).
		AndEqual("type", model.FollowerTypeUser)

	return service.QueryIDOnly(session, criteria, option.SortAsc("createDate"))
}

// ExportDocument returns a single Follower as a JSON string, for a User's data export
func (service *Follower) ExportDocument(session data.Session, userID primitive.ObjectID, followerID primitive.ObjectID) (string, error) {

	const location = "service.Follower.ExportDocument"

	// Load the Follower
	follower := model.NewFollower()
	if err := service.LoadByID(session, userID, followerID, &follower); err != nil {
		return "", derp.Wrap(err, location, "Loading Follower")
	}

	// Marshal the follower as JSON
	result, err := json.Marshal(follower)

	if err != nil {
		return "", derp.Wrap(err, location, "Marshaling Follower", "followerId: "+follower.FollowerID.Hex())
	}

	// Success
	return string(result), nil
}
