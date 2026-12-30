package model

import (
	"github.com/EmissarySocial/hannibal"
	"github.com/benpate/data/journal"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Object represents an unparseable ActivityPub object that is stored in the database.
type Object struct {
	ObjectID    primitive.ObjectID `json:"objectId"    bson:"_id"`         // Unique ID of this Object (assigned by the server)
	UserID      primitive.ObjectID `json:"userId"      bson:"userId"`      // UserID who created this Object
	Context     string             `json:"context"     bson:"context"`     // ActivityPubURL of the context that this object belongs to.
	Permissions sliceof.String     `json:"permissions" bson:"permissions"` // Permissions associated with this Object
	Value       mapof.Any          `json:"value"       bson:"value"`       // Value of the object

	HiddenConversations sliceof.String `json:"-" bson:"hiddenConversations,omitempty"` // Recipients whose conversation the User removed this message from

	journal.Journal `json:"-" bson:",inline"`
}

// NewObject returns a fully initialized, empty Object
func NewObject() Object {
	return Object{
		ObjectID:    primitive.NewObjectID(),
		Permissions: sliceof.NewString(),
		Value:       mapof.NewAny(),
	}
}

// ID is a part of the data.Object interface
// It returns the string version of the Object's ObjectID
func (object Object) ID() string {
	return object.ObjectID.Hex()
}

// GetJSONLD returns this object's JSON-LD, without the blind recipients in `bto` and `bcc`
// It is part of the JSONLDGetter interface
func (object Object) GetJSONLD() mapof.Any {

	const location = "model.Object.GetJSONLD"

	// RULE: AS2 §5.1 forbids disclosing blind recipients. Strip a copy, because an Update
	// still delivers to the full addressing in the stored value.
	result, err := hannibal.StripBlindRecipients(object.Value)

	// RULE: An object that cannot be stripped is not served at all. This method cannot
	// return an error, so it is reported and an empty document is returned.
	if err != nil {
		derp.Report(derp.Wrap(err, location, "Removing blind recipients", object.ObjectID.Hex()))
		return mapof.NewAny()
	}

	return result
}
