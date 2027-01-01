package service

import (
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Group manages all interactions with the Group collection
type Group struct {
}

// NewGroup returns a fully populated Group service
func NewGroup() Group {
	return Group{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *Group) Refresh(_ *Factory) {
	// Nothing to refresh
}

// Close stops any background processes controlled by this service
func (service *Group) Close() {
	// Nothing to close
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the Group collection for the provided database session
func (service *Group) collection(session data.Session) data.Collection {
	return session.Collection("Group")
}

// Count returns the number of records that match the provided criteria
func (service *Group) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns every Group that matches the provided criteria
func (service *Group) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.Group, error) {
	result := make([]model.Group, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// List returns an iterator containing all of the Groups who match the provided criteria
func (service *Group) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Load retrieves an Group from the database
func (service *Group) Load(session data.Session, criteria exp.Expression, result *model.Group) error {
	if err := service.collection(session).Load(notDeleted(criteria), result); err != nil {
		return derp.Wrap(err, "service.Group.Load", "Loading Group", criteria)
	}

	return nil
}

// Save adds/updates an Group in the database
func (service *Group) Save(session data.Session, group *model.Group, note string) error {

	// Validate the value before saving
	if err := service.Schema().Validate(group); err != nil {
		return derp.Wrap(err, "service.Group.Save", "Validating Group", group)
	}

	// Save the value to the database
	if err := service.collection(session).Save(group, note); err != nil {
		return derp.Wrap(err, "service.Group.Save", "Saving Group", group, note)
	}

	return nil
}

// Delete removes an Group from the database (virtual delete)
func (service *Group) Delete(session data.Session, group *model.Group, note string) error {

	const location = "service.Group.Delete"

	if err := service.collection(session).Delete(group, note); err != nil {
		return derp.Wrap(err, location, "Deleting Group", group, note)
	}

	// RULE: A deleted Group has no members, because access checks compare IDs and never load the Group.
	// This is one statement that changes many records, so it does not go through User.Save.
	if err := queries.UsersRemoveGroup(session.Context(), session.Collection("User"), group.GroupID); err != nil {
		return derp.Wrap(err, location, "Removing Users from Group", group.GroupID)
	}

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *Group) ObjectType() string {
	return "Group"
}

// ObjectNew returns a fully initialized model.Group as a data.Object.
func (service *Group) ObjectNew() data.Object {
	result := model.NewGroup()
	return &result
}

// ObjectID returns the unique ID of the provided Group. Implements the ModelService interface.
func (service *Group) ObjectID(object data.Object) primitive.ObjectID {

	if group, ok := object.(*model.Group); ok {
		return group.GroupID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every Group that matches the provided criteria. Implements the ModelService interface.
func (service *Group) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single Group as a data.Object. Implements the ModelService interface.
func (service *Group) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewGroup()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a Group in the database. Implements the ModelService interface.
func (service *Group) ObjectSave(session data.Session, object data.Object, comment string) error {
	if group, ok := object.(*model.Group); ok {
		return service.Save(session, group, comment)
	}
	return derp.Internal("service.Group.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a Group as deleted. Implements the ModelService interface.
func (service *Group) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if group, ok := object.(*model.Group); ok {
		return service.Delete(session, group, comment)
	}
	return derp.Internal("service.Group.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a Group. Implements the ModelService interface.
func (service *Group) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.Group", "Not Authorized")
}

// Schema returns the rosetta schema that describes a Group
func (service *Group) Schema() schema.Schema {
	return schema.New(model.GroupSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID loads a single model.Group object that matches the provided groupID
func (service *Group) LoadByID(session data.Session, groupID primitive.ObjectID, result *model.Group) error {
	criteria := exp.Equal("_id", groupID)
	return service.Load(session, criteria, result)
}

// ListByIDs returns every Group named in the provided list of IDs
func (service *Group) ListByIDs(session data.Session, groupIDs ...primitive.ObjectID) ([]model.Group, error) {

	result := make([]model.Group, 0, len(groupIDs))

	// If there are no groupIDs, then there's nothing to query.  Let's keep it simple, yes?
	if len(groupIDs) == 0 {
		return result, nil
	}

	// Build the criteria from the list of GroupIDs
	var criteria exp.Expression = exp.Empty()

	for _, groupID := range groupIDs {
		criteria = criteria.Or(exp.Equal("_id", groupID))
	}

	// Query the database for all matching groups
	it, err := service.List(session, criteria, option.SortAsc("label"))

	if err != nil {
		return nil, derp.Wrap(err, "service.Group.ListByIDs", "Executing query", criteria)
	}

	// Read the iterator into the result.  Appending (instead of indexing a pre-sized slice)
	// keeps a Group that no longer exists from arriving as a blank row in the result.
	for group := model.NewGroup(); it.Next(&group); group = model.NewGroup() {
		result = append(result, group)
	}

	return result, nil
}

// LoadByToken loads a single Group object that matches the provided token
func (service *Group) LoadByToken(session data.Session, token string, result *model.Group) error {

	const location = "service.Group.LoadByToken"

	// Trim whitespace around the token
	token = strings.Trim(token, " ")

	// RULE: An empty token names no Group, and would otherwise match every Group saved without one
	if token == "" {
		return derp.NotFound(location, "Group token is empty")
	}

	// If the token *looks* like an ObjectID then try that first.  If it works, then return in triumph
	if groupID, err := primitive.ObjectIDFromHex(token); err == nil {
		if err := service.LoadByID(session, groupID, result); err == nil {
			return nil
		}
	}

	// Otherwise, use the token as a groupID
	criteria := exp.Equal("token", token)
	return service.Load(session, criteria, result)
}

// ListByGroup returns all groups that match a provided group name
func (service *Group) ListByGroup(session data.Session, group string) (data.Iterator, error) {
	return service.List(session, exp.Equal("groupId", group))
}

// ListAsOptions returns every Group on this Domain, as form lookup codes sorted by label
func (service *Group) ListAsOptions(session data.Session) []form.LookupCode {

	result := make([]form.LookupCode, 0)

	it, err := service.List(session, exp.All(), option.SortAsc("label"))

	if err != nil {
		derp.Report(derp.Wrap(err, "service.Group.ListAsOptions", "Listing Groups"))
		return result
	}

	var group model.Group
	for it.Next(&group) {
		result = append(result, form.LookupCode{
			Label: group.Label,
			Value: group.GroupID.Hex(),
			Icon:  "people",
		})
	}

	return result
}

/******************************************
 * Custom Methods
 ******************************************/

// Startup seeds a new Domain with the default Groups defined by its Theme
func (service *Group) Startup(session data.Session, theme *model.Theme) error {

	const location = "service.Group.Startup"

	// Try to count the number of existing groups in the database
	count, err := service.Count(session, exp.All())

	if err != nil {
		return derp.Wrap(err, location, "Counting groups")
	}

	// If there are already groups in the database, then don't make any changes.
	if count > 0 {
		return nil
	}

	// Create groups
	groupSchema := schema.New(model.GroupSchema())

	for _, data := range theme.StartupGroups {
		group := model.NewGroup()

		if err := groupSchema.SetAll(&group, data); err != nil {
			return derp.Wrap(err, location, "Setting group data", data)
		}

		if err := service.Save(session, &group, "Created by Startup"); err != nil {
			return derp.Wrap(err, location, "Saving group", group)
		}
	}

	return nil
}
