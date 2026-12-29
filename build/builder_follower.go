package build

import (
	"bytes"
	"html/template"
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/rosetta/schema"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Follower builds objects from any model service that implements the ModelService interface
type Follower struct {
	_follower *model.Follower
	CommonWithTemplate
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// NewFollower returns a fully initialized `Follower` builder.
func NewFollower(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, template model.Template, follower *model.Follower, actionID string) (Follower, error) {

	const location = "build.NewFollower"

	common, err := NewCommonWithTemplate(factory, session, request, response, template, follower, actionID)

	if err != nil {
		return Follower{}, derp.Wrap(err, "build.NewFollower", "Creating new model")
	}

	// Enforce user permissions on the requested action
	if !common.UserCan(actionID) {
		if common._authorization.IsAuthenticated() {
			return Follower{}, derp.Forbidden(location, "Forbidden")
		} else {
			return Follower{}, derp.Unauthorized(location, "Anonymous user is not authorized to perform this action", actionID)
		}
	}

	builder := Follower{
		_follower:          follower,
		CommonWithTemplate: common,
	}

	return builder, nil
}

/******************************************
 * Custom Methods for Follower builder
 ******************************************/

// FollowingByURL returns a Following record for the current user and the given URL
// If the user is not authenticated, or the URL is not valid, then an empty Following record is returned.
// The UX uses this to label "mutual" follows
func (w Follower) FollowingByURL(url string) model.Following {

	if !w._authorization.IsAuthenticated() {
		return model.NewFollowing()
	}

	// Get following service and new following record
	followingService := w._factory.Following()
	following := model.NewFollowing()

	// Retrieve following record. Discard errors
	// nolint:errcheck
	_ = followingService.LoadByURL(w._session, w._authorization.UserID, url, &following)

	// Return the (possibly empty) Following record
	return following
}

// FollowerID returns the FollowerID property of this Follow
func (w Follower) FollowerID() primitive.ObjectID {
	return w._follower.FollowerID
}

// ParentType returns the ParentType property of this Follow
func (w Follower) ParentType() string {
	return w._follower.ParentType
}

// ParentID returns the ParentID property of this Follow
func (w Follower) ParentID() primitive.ObjectID {
	return w._follower.ParentID
}

// StateID returns the StateID of this Follower
func (w Follower) StateID() string {
	return w._follower.StateID
}

// Method returns the Method property of this Follow
func (w Follower) Method() string {
	return w._follower.Method
}

func (w Follower) MethodLabel() string {
	return w._follower.MethodLabel()
}

// Format returns the Format property of this Follow
func (w Follower) Format() string {
	return w._follower.Format
}

// Actor returns the actor being followed
func (w Follower) Actor() model.PersonLink {
	return w._follower.Actor
}

// Data returns a single data value from this Follow
func (w Follower) Data(value string) any {
	return w._follower.Data[value]
}

// CreateDate returns the CreateDate property of this Follow
func (w Follower) CreateDate() int64 {
	return w._follower.CreateDate
}

// UpdateDate returns the UpdateDate property of this Follow
func (w Follower) UpdateDate() int64 {
	return w._follower.UpdateDate
}

// ExpireDate returns the ExpireDate property of this Follow
func (w Follower) ExpireDate() int64 {
	return w._follower.ExpireDate
}

/******************************************
 * Builder Interface
 ******************************************/

// Follower returns the Follower record being built
func (w Follower) Follower() model.Follower {
	return *w._follower
}

// object returns the model object being built. Implements the Builder interface.
func (w Follower) object() data.Object {
	return w._follower
}

// objectType returns the name of the model type being built. Implements the Builder interface.
func (w Follower) objectType() string {
	return "Follower"
}

// objectID returns the unique ID of the object being built. Implements the Builder interface.
func (w Follower) objectID() primitive.ObjectID {
	return w._follower.FollowerID
}

// schema returns the rosetta schema that validates this object. Implements the Builder interface.
func (w Follower) schema() schema.Schema {
	return schema.New(model.FollowerSchema())
}

// service returns the ModelService that backs this Builder. Implements the Builder interface.
func (w Follower) service() service.ModelService {
	return w._factory.Follower()
}

// Label returns the display name of the actor who follows this object, or its address when it has no name
func (w Follower) Label() string {
	return first.String(w._follower.Actor.Name, w._follower.Actor.ProfileURL, w._follower.Actor.EmailAddress)
}

// Token returns the URL token of the record being built. Implements the Builder interface.
func (w Follower) Token() string {
	return ""
}

// PageTitle returns the human-friendly title to display at the top of the page. Implements the Builder interface.
func (w Follower) PageTitle() string {
	return ""
}

// Permalink returns the permanent URL of the record being built. Implements the Builder interface.
func (w Follower) Permalink() string {
	return ""
}

// BasePath returns the URL path of this object, without any action. Implements the Builder interface.
func (w Follower) BasePath() string {
	return ""
}

// UserCan returns TRUE if the signed-in User may run the named action. Implements the Builder interface.
func (w Follower) UserCan(string) bool {
	return false
}

// Render builds this object into HTML. Implements the Builder interface.
func (w Follower) Render() (template.HTML, error) {

	var buffer bytes.Buffer

	// Execute step (write HTML to buffer, update context)
	status := Pipeline(w._action.Steps).Get(w._factory, &w, &buffer)

	if status.Error != nil {
		err := derp.Wrap(status.Error, "build.Follower.Render", "Generating HTML")
		derp.Report(err)
		return "", err
	}

	// Success!
	status.Apply(w._response)
	return template.HTML(buffer.String()), nil // #nosec G203 -- buffer holds the action pipeline's own rendered output, already escaped by html/template
}

// View executes a separate view for this Stream
func (w Follower) View(actionID string) (template.HTML, error) {

	const location = "build.Follower.View"

	// Create a new builder (this will also validate the user's permissions)
	subStream, err := NewModel(w._factory, w._session, w._request, w._response, w._template, w._follower, actionID)

	if err != nil {
		return template.HTML(""), derp.Wrap(err, location, "Creating sub-builder")
	}

	// Generate HTML template
	return subStream.Render()
}

// setState moves the underlying object into the provided state
func (w Follower) setState(stateID string) error {
	return nil
}

// clone returns a copy of this Builder, pointed at a different action. Implements the Builder interface.
func (w Follower) clone(action string) (Builder, error) {
	return NewFollower(w._factory, w._session, w._request, w._response, w._template, w._follower, action)
}

// debug writes this Builder's state to the console. Implements the Builder interface.
func (w Follower) debug() {
	log.Debug().Interface("object", w.object()).Msg("builder_Model")
}
