package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Import is a part of the "Importable" interface, and saves an imported Follower to the new profile.
func (service *Follower) Import(session data.Session, _ *model.Import, importItem *model.ImportItem, user *model.User, document []byte) error {

	const location = "service.Follower.Import"

	// Unmarshal the JSON document into a new Follower
	follower := model.NewFollower()
	if err := json.Unmarshal(document, &follower); err != nil {
		return derp.Wrap(err, location, "Parsing remote document", "importItemId: "+importItem.ImportItemID.Hex())
	}

	// Update mapping values in the importItem
	importItem.RemoteID = follower.FollowerID
	importItem.LocalID = primitive.NewObjectID()

	// Map values from the original Follower into the new, local Follower
	follower.FollowerID = importItem.LocalID            // Use the new localID for this record
	follower.StateID = model.FollowerStateImportPending // Set a new State ID to finalize when we `Move`

	// RULE: The importing User is the one being followed, whoever the document names
	setImportedParent(&follower, user)

	// RULE: The other server knows this secret, which would confirm the email address of anyone
	follower.Data = mapof.NewAny()

	// Someone who already follows this User keeps the record they have
	isFollowing, err := service.hasImportedActor(session, &follower)

	if err != nil {
		return derp.Wrap(err, location, "Looking for an existing Follower", "importItemId: "+importItem.ImportItemID.Hex())
	}

	if isFollowing {
		return nil
	}

	// Save the Follower to the database
	if err := service.Save(session, &follower, "Imported"); err != nil {
		return derp.Wrap(err, location, "Saving imported Follower")
	}

	// A Man, A Plan, A Canal. Panama.
	return nil
}

// hasImportedActor returns TRUE if the User already has a Follower for the same actor as an imported one
func (service *Follower) hasImportedActor(session data.Session, follower *model.Follower) (bool, error) {

	const location = "service.Follower.hasImportedActor"

	actorID := follower.Actor.ProfileURL

	// Email addresses are stored in one form, so look for that one
	if follower.Method == model.FollowerMethodEmail {
		actorID = model.NormalizeEmailAddress(actorID)
	}

	// A record that names no actor cannot match another
	if actorID == "" {
		return false, nil
	}

	existing := model.NewFollower()
	err := service.LoadByActor(session, follower.ParentID, actorID, &existing)

	if err == nil {
		return true, nil
	}

	if derp.IsNotFound(err) {
		return false, nil
	}

	return false, derp.Wrap(err, location, "Loading Follower by actor", "parentId: "+follower.ParentID.Hex())
}

// UndoImport is a part of the "Importable" interface, and deletes imported Follower from the database
func (service *Follower) UndoImport(session data.Session, importItem *model.ImportItem) error {

	const location = "service.Follower.UndoImport"

	if err := service.HardDeleteByID(session, importItem.UserID, importItem.LocalID); err != nil {
		return derp.Wrap(err, location, "Deleting record", importItem.LocalID)
	}

	return nil
}

// setImportedParent makes the importing User the parent of an imported Follower
func setImportedParent(follower *model.Follower, user *model.User) {
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = user.UserID
}
