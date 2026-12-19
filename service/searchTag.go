package service

import (
	"slices"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchTag defines a service that manages all searchable tags in a domain.
type SearchTag struct {
	host string
}

// NewSearchTag returns a fully initialized SearchTag service
func NewSearchTag() SearchTag {
	return SearchTag{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *SearchTag) Refresh(factory *Factory) {
	service.host = factory.Hostname()
}

// Close stops any background processes controlled by this service
func (service *SearchTag) Close() {
	// Nothin to do here.
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the SearchTag collection for the provided database session
func (service *SearchTag) collection(session data.Session) data.Collection {
	return session.Collection("SearchTag")
}

// Count returns the number of SearchTag records that match the provided criteria
func (service *SearchTag) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns an slice of allthe SearchTags that match the provided criteria
func (service *SearchTag) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.SearchTag, error) {
	result := make([]model.SearchTag, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)

	return result, err
}

// List returns an iterator containing all of the SearchTags that match the provided criteria
func (service *SearchTag) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Load retrieves an SearchTag from the database
func (service *SearchTag) Load(session data.Session, criteria exp.Expression, searchTag *model.SearchTag) error {

	if err := service.collection(session).Load(notDeleted(criteria), searchTag); err != nil {
		return derp.Wrap(err, "service.SearchTag.Load", "Loading SearchTag", criteria)
	}

	return nil
}

// LoadWithOptions retrieves a single SearchTag from the database, with additional options
func (service *SearchTag) LoadWithOptions(session data.Session, criteria exp.Expression, searchTag *model.SearchTag, options ...option.Option) error {

	const location = "service.SearchTag.LoadWithOptions"

	options = append(options, option.MaxRows(1))

	results, err := service.Query(session, criteria, options...)

	if err != nil {
		return derp.Wrap(err, location, "Loading SearchTag", criteria)
	}

	if len(results) == 0 {
		return derp.NotFound(location, "SearchTag not found", criteria)
	}

	*searchTag = results[0]

	return nil
}

// Save adds/updates an SearchTag in the database
func (service *SearchTag) Save(session data.Session, searchTag *model.SearchTag, note string) error {

	const location = "service.SearchTag.Save"

	// Calculate the searchable value for this SearchTag
	searchTag.Value = model.ToToken(searchTag.Name)

	// Validate the value before saving
	if err := service.Schema().Validate(searchTag); err != nil {
		return derp.Wrap(err, location, "Validating SearchTag", searchTag)
	}

	// Save the searchTag to the database
	if err := service.collection(session).Save(searchTag, note); err != nil {
		return derp.Wrap(err, location, "Saving SearchTag", searchTag, note)
	}

	return nil
}

// Delete removes an SearchTag from the database (virtual delete)
func (service *SearchTag) Delete(session data.Session, searchTag *model.SearchTag, note string) error {

	// Delete this SearchTag
	if err := service.collection(session).Delete(searchTag, note); err != nil {
		return derp.Wrap(err, "service.SearchTag.Delete", "Deleting SearchTag", searchTag, note)
	}

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *SearchTag) ObjectType() string {
	return "SearchTag"
}

// ObjectNew returns a fully initialized model.SearchTag as a data.Object.
func (service *SearchTag) ObjectNew() data.Object {
	result := model.NewSearchTag()
	return &result
}

// ObjectID returns the unique ID of the provided SearchTag. Implements the ModelService interface.
func (service *SearchTag) ObjectID(object data.Object) primitive.ObjectID {

	if mention, ok := object.(*model.SearchTag); ok {
		return mention.SearchTagID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every SearchTag that matches the provided criteria. Implements the ModelService interface.
func (service *SearchTag) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single SearchTag as a data.Object. Implements the ModelService interface.
func (service *SearchTag) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewSearchTag()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a SearchTag in the database. Implements the ModelService interface.
func (service *SearchTag) ObjectSave(session data.Session, object data.Object, comment string) error {
	if searchTag, ok := object.(*model.SearchTag); ok {
		return service.Save(session, searchTag, comment)
	}
	return derp.Internal("service.SearchTag.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a SearchTag as deleted. Implements the ModelService interface.
func (service *SearchTag) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if searchTag, ok := object.(*model.SearchTag); ok {
		return service.Delete(session, searchTag, comment)
	}
	return derp.Internal("service.SearchTag.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a SearchTag. Implements the ModelService interface.
func (service *SearchTag) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.SearchTag", "Not Authorized")
}

// Schema returns the rosetta schema that describes a SearchTag
func (service *SearchTag) Schema() schema.Schema {
	return schema.New(model.SearchTagSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID retrieves a single SearchTag using its unique ID
func (service *SearchTag) LoadByID(session data.Session, searchTagID primitive.ObjectID, searchTag *model.SearchTag) error {
	criteria := exp.Equal("_id", searchTagID)
	return service.Load(session, criteria, searchTag)
}

// LoadByValue retrieves a SearchTag using its display value, ignoring case
func (service *SearchTag) LoadByValue(session data.Session, value string, searchTag *model.SearchTag) error {
	criteria := exp.Equal("value", model.ToToken(value))
	return service.LoadWithOptions(session, criteria, searchTag, option.CaseSensitive(false))
}

// Upsert verifies that a SearchTag exists in the database, and creates it if it does not.
func (service *SearchTag) Upsert(session data.Session, tagName string) error {

	searchTag := model.NewSearchTag()
	value := model.ToToken(tagName)

	// Try to find the SearchTag in the database
	err := service.LoadByValue(session, value, &searchTag)

	// If it exists, then we're done
	if err == nil {
		return nil
	}

	// If "not found" then create a new SearchTag``
	if derp.IsNotFound(err) {

		// Set default values for the new SearchTag
		searchTag.Name = tagName

		if inner := service.Save(session, &searchTag, "Found New SearchTag"); inner != nil {
			return derp.Wrap(inner, "service.SearchTag.Upsert", "Saving SearchTag", value)
		}

		return nil
	}

	// Otherwise, return the error to the caller. (This should never happen)
	return derp.Wrap(err, "service.SearchTag.Upsert", "Loading SearchTag", value)
}

// ListGroups returns a distinct list of all the groups that are used by SearchTags
func (service *SearchTag) ListGroups(session data.Session) []form.LookupCode {

	const location = "service.SearchTag.ListGroups"

	collection := service.collection(session)
	groups, err := queries.SearchTags_Groups(collection)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Reading distinct groups"))
		return []form.LookupCode{}
	}

	result := make([]form.LookupCode, len(groups))

	for index, group := range groups {
		result[index] = form.LookupCode{
			Value: group,
			Label: group,
		}
	}

	return result
}

// FindAllowedTags returns a list of tag VALUES that match the query string
func (service *SearchTag) FindAllowedTags(session data.Session, query string) ([]string, error) {

	const location = "service.SearchTag.FindAllowedTags"

	// Split tags into a slice and normalize tag names
	tagValues := parse.Split(query)
	tagValues = slice.Map(tagValues, model.ToToken)

	// Query the database for ALLOWED and FEATURED tags that match
	criteria := exp.In("value", tagValues).
		AndIn("stateId", []int{model.SearchTagStateAllowed, model.SearchTagStateFeatured})

	searchTags, err := service.Query(session, criteria, option.Fields("value"))

	if err != nil {
		return []string{}, derp.Wrap(err, location, "Querying SearchTags", criteria)
	}

	// Map the results into a single string value
	result := slice.Map(searchTags, func(tag model.SearchTag) string {
		return tag.Value
	})

	return result, nil
}

// QueryAllowedByPrefix returns the ALLOWED and FEATURED tags whose value begins with the prefix, alphabetically.
func (service *SearchTag) QueryAllowedByPrefix(session data.Session, prefix string, limit int64) ([]model.SearchTag, error) {

	token := model.ToToken(prefix)

	// RULE: A prefix of only punctuation leaves no token, and an empty prefix would match every tag
	if token == "" {
		return []model.SearchTag{}, nil
	}

	criteria := exp.BeginsWith("value", token).
		AndIn("stateId", []int{model.SearchTagStateAllowed, model.SearchTagStateFeatured})

	return service.Query(session, criteria, option.SortAsc("value"), option.MaxRows(limit))
}

// QueryByValue returns all tags in a list
func (service *SearchTag) QueryByValue(session data.Session, values []string, options ...option.Option) (sliceof.Object[model.SearchTag], error) {

	// RULE: No values match no tags. A nil list would also send `$in: null`, which MongoDB rejects.
	if len(values) == 0 {
		return sliceof.NewObject[model.SearchTag](), nil
	}

	criteria := exp.In("value", values)
	return service.Query(session, criteria, options...)
}

/******************************************
 * Custom Actions
 ******************************************/

// NormalizeTags takes a list of tag names and verifies it against tags in the database.
// Tags using canonical names will be returned. Blocked tags will not be included.
// If a tag does not exist in the database, then the provided name will be used.
func (service *SearchTag) NormalizeTags(session data.Session, tagNames ...string) (sliceof.String, sliceof.String, error) {

	const location = "service.SearchTag.NormalizeTags"

	// Sort a copy, so the caller's slice keeps its order, then keep one name per token
	sorted := slices.Clone(tagNames)
	slices.Sort(sorted)

	tagNames = make([]string, 0, len(sorted))
	tagValues := make([]string, 0, len(sorted))

	for _, tagName := range sorted {
		if tagValue := model.ToToken(tagName); !slices.Contains(tagValues, tagValue) {
			tagNames = append(tagNames, tagName)
			tagValues = append(tagValues, tagValue)
		}
	}

	// Retrieve all matching tags (sorted by value)
	dbTags, err := service.QueryByValue(session, tagValues, option.SortAsc("value"))

	// RULE: A failed lookup keeps the names as written, as an unknown tag would, so callers never wipe their tags
	if err != nil {
		return sliceof.String(tagNames), sliceof.String(tagValues), derp.Wrap(err, location, "Querying existing tags")
	}

	// Initialize Result values
	resultNames := make(sliceof.String, 0, len(tagNames))
	resultValues := make(sliceof.String, 0, len(tagNames))

	// Loop through tagNames AND tagValues
	for tagIndex := range tagNames {

		tagName := tagNames[tagIndex]
		tagValue := tagValues[tagIndex]

		// Search for the tagValue in the database results
		dbTag, found := dbTags.Find(func(tag model.SearchTag) bool { // nolint:scopeguard (readability)
			return tag.Value == tagValue
		})

		if found {

			// Add non-blocked tags to the result, once each
			if dbTag.StateID != model.SearchTagStateBlocked && !slices.Contains(resultValues, dbTag.Value) {
				resultNames = append(resultNames, dbTag.Name)
				resultValues = append(resultValues, dbTag.Value)
			}

			continue
		}

		// Add new tags to the result (these will be "Waiting")
		resultNames = append(resultNames, tagName)
		resultValues = append(resultValues, tagValue)
	}

	// Sort the values
	slices.Sort(resultValues)

	// Success?!?!?
	return resultNames, resultValues, nil
}
