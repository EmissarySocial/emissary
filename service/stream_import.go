package service

import (
	"encoding/json"
	"maps"
	"math"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/data"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Import is a part of the "Importable" interface, and saves an imported Stream to the new profile.
func (service *Stream) Import(session data.Session, importRecord *model.Import, importItem *model.ImportItem, user *model.User, document []byte) error {

	const location = "service.Stream.Import"

	// Unmarshal the JSON document into a new Stream
	stream := model.NewStream()
	if err := json.Unmarshal(document, &stream); err != nil {
		return derp.Wrap(err, location, "Parsing remote document", document)
	}

	// Update mapping values in the importItem
	importItem.RemoteID = stream.StreamID
	importItem.LocalID = primitive.NewObjectID()

	// RULE: A source server may claim only its own URLs, because /.imported redirects each one for the whole domain
	if uri.IsSameOrigin(stream.URL, importRecord.SourceURL) {
		importItem.RemoteURL = stream.URL
	}

	// Map values from the original Stream into the new, local Stream
	stream.StreamID = importItem.LocalID    // Use the new localID for this record
	stream.AttributedTo = user.PersonLink() // Associate the Stream with the LOCAL user
	stream.URL = ""                         // This will be recalculated by the StreamService.Save
	stream.CreateDate = 0                   // Reset the createDate so that we will INSERT the record

	// Place the Stream beneath its imported parent, and drop what its owner could not have made here
	if err := service.localizeImported(session, importItem, user, &stream); err != nil {
		return derp.Wrap(err, location, "Localizing imported Stream", stream.StreamID)
	}

	// Import and Map Attachments
	if err := service.importService.ImportAttachments(session, importRecord, importItem, &stream); err != nil {
		return derp.Wrap(err, location, "Importing Attachments")
	}

	// Save the Stream to the database, without sending it to anyone
	if err := service.saveImported(session, &stream); err != nil {
		return derp.Wrap(err, location, "Saving imported Stream")
	}

	// The stream.URL is recalculated in the service.Save method.
	// Set the new (local) URL to the freshly-calculated URL for the new Stream record.
	importItem.LocalURL = stream.URL

	// A Man, A Plan, A Canal. Panama.
	return nil
}

// localizeImported rewrites a Stream from another server so that it holds only what its owner could create here.
// It drops the values listed in AGENTS.md, and returns an error if the Stream cannot be placed safely.
func (service *Stream) localizeImported(session data.Session, importItem *model.ImportItem, user *model.User, stream *model.Stream) error {

	const location = "service.Stream.localizeImported"

	// RULE: Each of these belongs to the source server, or grants something on this one
	stream.MovedTo = ""
	stream.Token.Set("") // Save makes a new one
	stream.Widgets = model.NewStreamWidgets()
	stream.Circles = mapof.NewObject[id.Slice]()
	stream.Products = mapof.NewObject[id.Slice]()
	stream.Syndication = delta.NewSlice[string]()

	// Remember whether the source server showed this Stream to everyone
	wasPublic := stream.DefaultAllowAnonymous()

	// Choose a Template and a parent that belong together
	template, isExact, err := service.placeImported(session, importItem, user, stream)

	if err != nil {
		return derp.Wrap(err, location, "Placing Stream", "templateId: "+stream.TemplateID)
	}

	// RULE: The Template must define the State
	if !template.IsValidState(stream.StateID.Value()) {
		stream.StateID.Set("default")
		isExact = false
	}

	// Keep only the sharing and the data that the Template allows
	stream.Groups = importedGroups(&template, stream.Groups)
	stream.Data = importedData(&template, stream.Data)

	if isExact {
		return nil
	}

	// RULE: A substitute Template, State, or parent must not publish what the source server kept private
	if err := service.inheritPermissions(session, stream); err != nil {
		return derp.Wrap(err, location, "Inheriting permissions from parent", stream.ParentID)
	}

	service.calcDefaultAllow(&template, stream)

	if stream.DefaultAllowAnonymous() && !wasPublic {
		return derp.BadRequest(location, "This private item would become public, because its template is not available here", "templateId: "+template.TemplateID)
	}

	// Papers, please.
	return nil
}

// placeImported places a Stream beneath its imported parent, or in the User's outbox if its Template does not fit there.
// It returns the Template used, and TRUE if the Stream kept the Template and the parent that it named.
func (service *Stream) placeImported(session data.Session, importItem *model.ImportItem, user *model.User, stream *model.Stream) (model.Template, bool, error) {

	const location = "service.Stream.placeImported"

	// RULE: The parent must be a record that this Import brought
	parentItem := model.NewImportItem()

	if err := service.importItemService.loadImported(session, importItem, user.UserID, stream.ParentID, &parentItem); err != nil {
		return model.Template{}, false, derp.ReportAndReturn(derp.Wrap(err, location, "Mapping ParentID", "userID: "+user.UserID.Hex(), "parentID: "+stream.ParentID.Hex()))
	}

	// RULE: So must every ancestor, although Save recalculates the list from the parent
	for index, ancestorID := range stream.ParentIDs {
		ancestorItem := model.NewImportItem()

		if err := service.importItemService.loadImported(session, importItem, user.UserID, ancestorID, &ancestorItem); err != nil {
			return model.Template{}, false, derp.Wrap(err, location, "Mapping ParentIDs", "index: "+convert.String(index), "parentID: "+ancestorID.Hex())
		}
	}

	// The User's own Streams go in their outbox.  A document that names no Template has none to replace.
	if parentItem.Type == importItemTypeUser {

		requested := stream.TemplateID
		template, err := service.placeImportedInOutbox(user, stream)

		if err != nil {
			return model.Template{}, false, derp.Wrap(err, location, "Placing Stream in outbox")
		}

		return template, (requested == "") || (requested == template.TemplateID), nil
	}

	// RULE: Nothing else but a Stream can hold a Stream
	if parentItem.Type != importItemTypeStream {
		return model.Template{}, false, derp.BadRequest(location, "Parent must be a User or a Stream", "type: "+parentItem.Type)
	}

	parent := model.NewStream()

	if err := service.LoadByID(session, parentItem.LocalID, &parent); err != nil {
		return model.Template{}, false, derp.Wrap(err, location, "Loading imported parent", parentItem.LocalID)
	}

	// Keep the Stream beneath its parent if its Template fits there
	if template, err := service.templateService.Load(stream.TemplateID); err == nil {
		if err := service.SetLocationChild(&template, stream, &parent); err == nil {
			return template, true, nil
		}
	}

	// Otherwise, it stands on its own
	template, err := service.placeImportedInOutbox(user, stream)

	if err != nil {
		return model.Template{}, false, derp.Wrap(err, location, "Placing child Stream in outbox")
	}

	return template, false, nil
}

// placeImportedInOutbox places a Stream in the User's outbox, using the first Template that fits: its own,
// the one that the User's outbox Template maps its type to, or the default for short posts
func (service *Stream) placeImportedInOutbox(user *model.User, stream *model.Stream) (model.Template, error) {

	const location = "service.Stream.placeImportedInOutbox"

	templateIDs := []string{
		stream.TemplateID,
		service.templateService.OutboxTemplateID(user.OutboxTemplate, stream.SocialRole),
		DefaultOutboxTemplateID,
	}

	for _, templateID := range templateIDs {

		template, err := service.templateService.Load(templateID)

		// A Template that is not installed here is passed over
		if err != nil {
			continue
		}

		// So is one that an outbox cannot contain
		if err := service.SetLocationOutbox(&template, stream, user.UserID); err != nil {
			continue
		}

		return template, nil
	}

	return model.Template{}, derp.BadRequest(location, "No template is available for this item", "templateId: "+stream.TemplateID)
}

// importedGroups returns the grants to everyone, or to signed-in users, that the Template's own sharing steps offer.
// All other imported Groups name records on the source server.
func importedGroups(template *model.Template, groups mapof.Object[id.Slice]) mapof.Object[id.Slice] {

	result := mapof.NewObject[id.Slice]()

	for _, action := range template.Actions {
		addImportedGroups(action.Steps, groups, result)
	}

	return result
}

// addImportedGroups copies into result each magic Group that a sharing step in the list, or nested in it, offers
func addImportedGroups(steps []step.Step, groups mapof.Object[id.Slice], result mapof.Object[id.Slice]) {

	// keep copies one Group into the result, if the source Stream granted it
	keep := func(role string, groupID primitive.ObjectID) {

		if !groups[role].Contains(groupID) {
			return
		}

		if result[role].Contains(groupID) {
			return
		}

		result[role] = append(result[role], groupID)
	}

	for _, current := range steps {

		switch typed := current.(type) {

		case step.SetCircleSharing:
			keep(typed.Role, model.MagicGroupIDAnonymous)

		case step.SetSimpleSharing:
			keep(typed.Role, model.MagicGroupIDAnonymous)
			keep(typed.Role, model.MagicGroupIDAuthenticated)

		case step.SetSharing:

			if typed.Group == model.MagicRoleAnonymous {
				keep(typed.Role, model.MagicGroupIDAnonymous)
			}

			if typed.Group == model.MagicRoleAuthenticated {
				keep(typed.Role, model.MagicGroupIDAuthenticated)
			}
		}

		for _, nested := range step.Nested(current) {
			addImportedGroups(nested, groups, result)
		}
	}
}

// importedData returns the imported values that the Template's schema declares and accepts
func importedData(template *model.Template, values mapof.Any) mapof.Any {

	result := mapof.NewAny()
	element, ok := template.Schema.GetObjectElement("data")

	if !ok {
		return result
	}

	for key, value := range values {

		// RULE: The schema must declare the value, by name or with a wildcard
		property, isDeclared := element.Properties[key]

		if !isDeclared {
			property = element.Wildcard
		}

		if property == nil {
			continue
		}

		// Check each value alone, so that a bad one does not cost the Stream the others
		single := schema.New(schema.Object{Properties: schema.ElementMap{
			"data": schema.Object{Properties: schema.ElementMap{key: property}},
		}})

		if _, err := single.Normalize(&mapof.Any{"data": maps.Clone(values)}); err != nil {
			continue
		}

		// Save normalizes the value itself, with the rest of the Stream
		result[key] = value
	}

	return result
}

// saveImported stores a Stream from another server and records that followers hold it as it stands.
// It sends nothing: the import copies the outbox too, so the User's history is not delivered again.
func (service *Stream) saveImported(session data.Session, stream *model.Stream) error {

	const location = "service.Stream.saveImported"

	// RULE: An older server's export dates a Stream that was never published at the end of time
	if stream.PublishDate == math.MaxInt64 {
		stream.PublishDate = 0
	}

	if err := service.save(session, stream, "Imported", outboxModeImport); err != nil {
		return derp.Wrap(err, location, "Saving Stream", stream.StreamID)
	}

	// RULE: An empty fingerprint would send a late Create at the Stream's next edit.  With one
	// recorded, a later edit sends an Update, and a later delete sends a Delete.
	if err := service.markFollowersCurrent(session, stream); err != nil {
		return derp.Wrap(err, location, "Recording what followers hold", stream.StreamID)
	}

	// Nothing to see here.  Move along.
	return nil
}

// UndoImport is a part of the "Importable" interface, and deletes imported Stream from the database
func (service *Stream) UndoImport(session data.Session, importItem *model.ImportItem) error {

	const location = "service.Stream.UndoImport"

	// Remove all Attachments.  Their files are removed by a queued task, after the commit.
	if err := service.attachmentService.DeleteAll(session, model.AttachmentObjectTypeStream, importItem.LocalID, "Import undone"); err != nil {
		return derp.Wrap(err, location, "Deleting Attachments for Stream", importItem.LocalID)
	}

	// Remove the Stream
	if err := service.HardDeleteByID(session, importItem.LocalID); err != nil {
		return derp.Wrap(err, location, "Deleting Stream", importItem.LocalID)
	}

	return nil
}
