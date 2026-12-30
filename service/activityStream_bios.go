package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchActorBios finds cached profiles whose bio contains every one of the words and satisfies matches,
// among the people who asked to be discoverable.
func (service *ActivityStream) SearchActorBios(words []string, matches func(bio string) bool, limit int64) ([]model.PersonLink, error) {

	const location = "service.ActivityStream.SearchActorBios"

	ctx, cancel := timeoutContext(2)
	defer cancel()

	// RULE: A bio is searched only if its owner opted in, which is what "discoverable" means
	// The username is compared to "" so that the partial index idx_Document_Actor is used.
	criteria := exp.And(
		exp.GreaterThan("object.preferredUsername", ""),
		exp.In("object.type", []string{vocab.ActorTypePerson, vocab.ActorTypeService, vocab.ActorTypeGroup, vocab.ActorTypeOrganization}),
		exp.Equal("object."+vocab.PropertyTootDiscoverable, true),
	)

	// Every typed word must be in the bio
	for _, word := range words {
		criteria = exp.And(criteria, exp.Contains("object.summary", word))
	}

	// RULE: The zero UserID reads only the documents stored for everyone
	iterator, err := service.documentIterator(ctx, primitive.NilObjectID, criteria, option.MaxRows(limit))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database")
	}

	defer derp.ReportFunc(iterator.Close)

	// The database also finds markup and the middles of words, so check each bio itself
	result := make([]model.PersonLink, 0)

	for value := ascache.NewValue(); iterator.Next(&value); value = ascache.NewValue() {
		if document := value.AsDocument(); matches(document.Summary()) {
			result = append(result, actorPersonLink(document))
		}
	}

	if err := iterator.Error(); err != nil {
		return nil, derp.Wrap(err, location, "Reading results")
	}

	// Enough about me
	return result, nil
}
