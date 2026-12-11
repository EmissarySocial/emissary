package queries

import (
	"errors"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ClaimSearchIndex starts a search index rebuild by writing the provided status onto the Domain,
// but only when no rebuild is running or the running one has reported nothing since staleBefore.
// It returns the updated Domain, or nil when another rebuild holds the claim.
func ClaimSearchIndex(session data.Session, status model.DomainSearchIndex, staleBefore int64) (*model.WritableDomain, error) {

	// A rebuild may start where none has run, where the last one ended, or where one went quiet
	filter := bson.M{
		"$or": bson.A{
			bson.M{"searchIndex": nil},
			bson.M{"searchIndex.stateId": bson.M{"$ne": model.DomainSearchIndexStateRunning}},
			bson.M{"searchIndex.heartbeatDate": bson.M{"$lt": staleBefore}},
		},
	}

	return setSearchIndex(session, "queries.ClaimSearchIndex", filter, status)
}

// SetSearchIndex writes the provided status onto the Domain, but only while the rebuild that
// began at status.StartDate still holds the claim.  It returns the updated Domain, or nil when
// a newer rebuild has claimed the Domain since.
func SetSearchIndex(session data.Session, status model.DomainSearchIndex) (*model.WritableDomain, error) {

	// The run that owns the status may write it, and so may any run whose status a
	// whole-record Domain save has erased
	filter := bson.M{
		"$or": bson.A{
			bson.M{"searchIndex": nil},
			bson.M{"searchIndex.startDate": status.StartDate},
		},
	}

	return setSearchIndex(session, "queries.SetSearchIndex", filter, status)
}

// setSearchIndex replaces the Domain's searchIndex with the provided status when the Domain matches
// the filter, and returns the whole updated Domain, or nil when it does not match
func setSearchIndex(session data.Session, location string, filter bson.M, status model.DomainSearchIndex) (*model.WritableDomain, error) {

	// Guarantee that we're using MongoDB
	collection := mongoCollection(session.Collection("Domain"))

	if collection == nil {
		return nil, derp.Internal(location, "Collection must be a MongoDB collection")
	}

	// RULE: One field, never a whole-record save, which would overwrite a settings edit made meanwhile
	update := bson.M{"$set": bson.M{"searchIndex": status}}
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)

	writableDomain := model.NewWritableDomain()
	err := collection.FindOneAndUpdate(session.Context(), filter, update, opts).Decode(&writableDomain)

	// No matching Domain means another rebuild holds the claim
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}

	if err != nil {
		return nil, derp.Wrap(err, location, "Writing search index status")
	}

	return &writableDomain, nil
}
