package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/vocab"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchActors finds cached profiles whose name contains the text, or whose username starts with
// the username given.  It reads only the cache, and never fetches.
func (service *ActivityStream) SearchActors(text string, username string, limit int64) ([]model.PersonLink, error) {

	const location = "service.ActivityStream.SearchActors"

	ctx, cancel := timeoutContext(2)
	defer cancel()

	// The profile's own type is matched, because a cached profile may have no metadata.documentCategory,
	// and its username is compared to "" so that the partial index idx_Document_Actor is used.
	// RULE: An Application is almost always a server's own actor, so it is not one of the types
	criteria := exp.And(
		exp.GreaterThan("object.preferredUsername", ""),
		exp.In("object.type", []string{vocab.ActorTypePerson, vocab.ActorTypeService, vocab.ActorTypeGroup, vocab.ActorTypeOrganization}),
		exp.Or(
			exp.BeginsWith("object.preferredUsername", username),
			exp.Contains("object.name", text),
		),
	)

	// RULE: The zero UserID reads only the documents stored for everyone
	iterator, err := service.documentIterator(ctx, primitive.NilObjectID, criteria, option.MaxRows(limit))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database")
	}

	defer derp.ReportFunc(iterator.Close)

	// Map each document to a PersonLink
	result := make([]model.PersonLink, 0)

	for value := ascache.NewValue(); iterator.Next(&value); value = ascache.NewValue() {
		result = append(result, actorPersonLink(value.AsDocument()))
	}

	// RULE: A search cut short is an error, never a shorter list
	if err := iterator.Error(); err != nil {
		return nil, derp.Wrap(err, location, "Reading results")
	}

	// I know a guy.
	return result, nil
}
