package model

import (
	"encoding/json"
	"maps"

	"github.com/benpate/data/journal"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// InboxActivity represents a single ActivityPub activity delivered to a User's inbox.
// The original document is retained verbatim in RawActivity; every other field is a
// server-computed projection of it, used for querying, filtering, and rule evaluation.
// MLS direct messages are one special case among many, identified by MediaType ==
// vocab.MediaTypeMLS -- those are opaque to the server and forwarded to MLS clients as
// requested, which is what this comment used to describe as if it were the whole type.
type InboxActivity struct {
	InboxActivityID primitive.ObjectID `json:"inboxActivityId" bson:"_id"`                   // Unique identifier for this InboxActivity
	UserID          primitive.ObjectID `json:"userId"          bson:"userId"`                // The user that received this InboxActivity
	ActorID         string             `json:"actorId"         bson:"actorId"`               // The ID/URL of the actor that sent this InboxActivity (e.g. "https://example.com/users/alice")
	ActivityID      string             `json:"activityId"      bson:"activityId"`            // The ID/URL of this InboxActivity
	ActivityType    string             `json:"activityType"    bson:"activityType"`          // The type of Activity received (Create, Update, Like, Follow, etc.)
	Context         string             `json:"context"         bson:"context"`               // The ID/URL of the context of this activity (e.g. the conversation thread)
	ObjectID        string             `json:"objectId"        bson:"objectId"`              // The ID/URL of the Object of this Activity
	ObjectType      string             `json:"objectType"      bson:"objectType"`            // The type of Object of this Activity is about (Note, Person, etc.)
	MediaType       string             `json:"mediaType"       bson:"mediaType"`             // The media type of the content (e.g. "message/mls")
	RawActivity     mapof.Any          `json:"rawActivity"     bson:"rawActivity"`           // The original, unprocessed activity received by the server
	PublishedDate   int64              `json:"publishedDate"   bson:"publishedDate"`         // Unix epoch (in milliseconds) when this InboxActivity was published
	ReceivedDate    int64              `json:"receivedDate"    bson:"receivedDate"`          // Unix epoch (in milliseconds) when this InboxActivity was received by the server
	IsPublic        bool               `json:"isPublic"        bson:"isPublic"`              // Whether this activity was addressed to the public (i.e. "Public")
	IsDirect        bool               `json:"isDirect"        bson:"isDirect"`              // Whether this activity belongs in the User's conversations (server-computed at receipt)
	Disposition     RuleDisposition    `json:"disposition"     bson:"disposition,omitempty"` // The sender's rule disposition at receive time (server-computed; not in the JSON schema)

	journal.Journal `json:"-" bson:",inline"`
}

// NewInboxActivity returns a fully initialized InboxActivity with a unique ID
func NewInboxActivity() InboxActivity {
	return InboxActivity{
		InboxActivityID: primitive.NewObjectID(),
	}
}

// ID returns the string version of the InboxActivity's unique identifier
func (inboxActivity InboxActivity) ID() string {
	return inboxActivity.InboxActivityID.Hex()
}

// GetJSONLD returns the original JSON-LD document that was received by the server for this InboxActivity
func (inboxActivity InboxActivity) GetJSONLD() mapof.Any {
	return inboxActivity.RawActivity
}

// NotPublic returns true if this activity is not addressed to the public (i.e. "Public")
func (inboxActivity InboxActivity) NotPublic() bool {
	return !inboxActivity.IsPublic
}

// String returns the RawActivity of this InboxActivity as a JSON string
func (inboxActivity InboxActivity) String() string {

	// Marshal the activity as JSON
	data, err := json.Marshal(inboxActivity.RawActivity)

	// Report errors (this should never happen)
	if err != nil {
		derp.Report(derp.Wrap(err, "model.InboxActivity.String", "Marshaling RawActivity (this should never happen)", inboxActivity.RawActivity))
	}

	// Success. Always success.
	return string(data)
}

// LabeledJSON returns the RawActivity as a JSON string with the server-generated "emissary:labels"
// property applied from the stored Disposition. The stored RawActivity is not modified.
func (inboxActivity InboxActivity) LabeledJSON() string {

	// Work on a copy: ApplyLabels only touches the top-level key, so a shallow clone is enough
	value := maps.Clone(inboxActivity.RawActivity)

	if value == nil {
		value = mapof.Any{}
	}

	// Apply (or scrub) the reserved labels property
	inboxActivity.Disposition.ApplyLabels(value)

	// Marshal the labeled activity as JSON
	data, err := json.Marshal(value)

	// Report errors (this should never happen)
	if err != nil {
		derp.Report(derp.Wrap(err, "model.InboxActivity.LabeledJSON", "Marshaling RawActivity (this should never happen)", value))
	}

	// Ta-da!
	return string(data)
}
