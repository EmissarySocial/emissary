package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// CreateContext creates the Collection whose URL is the context key of the direct messages that a
// User starts. It lists no messages, because each is read by its own addressing.
func (service *Collection) CreateContext(session data.Session, userID primitive.ObjectID) (model.Collection, error) {

	const location = "service.Collection.CreateContext"

	collection := model.NewCollection()
	collection.UserID = userID
	collection.CollectionType = model.CollectionTypeContext

	if err := service.Save(session, &collection, "Created for a direct message"); err != nil {
		return model.Collection{}, derp.Wrap(err, location, "Creating context", "userId: "+userID.Hex())
	}

	return collection, nil
}
