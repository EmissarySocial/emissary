package upgrades

import (
	"context"
	"fmt"
	"slices"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Version50 adds numbers and non-Latin words to the index of every SearchResult, and indexes every
// saved SearchQuery word by word.  It works from the saved text, so it is safe to run more than once.
func Version50(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version50"

	fmt.Println("... Version 50")

	results, err := version50SearchResults(ctx, session.Collection("SearchResult"))

	if err != nil {
		return derp.Wrap(err, location, "Indexing SearchResults")
	}

	queries, err := version50SearchQueries(ctx, session.Collection("SearchQuery"))

	if err != nil {
		return derp.Wrap(err, location, "Indexing SearchQueries")
	}

	fmt.Println("...... indexed " + fmt.Sprint(results) + " search results and " + fmt.Sprint(queries) + " saved searches")

	return nil
}

// version50SearchResults rebuilds the index of every SearchResult from its text and tags, and returns
// how many changed
func version50SearchResults(ctx context.Context, collection *mongo.Collection) (int, error) {

	const location = "queries.upgrades.version50SearchResults"

	// Read only what the index is made from
	cursor, err := collection.Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"text": 1, "tags": 1, "index": 1}))

	if err != nil {
		return 0, derp.Wrap(err, location, "Finding SearchResults")
	}

	defer func() { _ = cursor.Close(context.WithoutCancel(ctx)) }()

	changed := 0

	for cursor.Next(ctx) {

		record := struct {
			ID    primitive.ObjectID `bson:"_id"`
			Text  string             `bson:"text"`
			Tags  sliceof.String     `bson:"tags"`
			Index sliceof.String     `bson:"index"`
		}{}

		if err := cursor.Decode(&record); err != nil {
			return changed, derp.Wrap(err, location, "Decoding SearchResult")
		}

		// RULE: Build the index as SearchResult.Save does: sorted, with no duplicates
		index := model.SearchIndexTokens(record.Text)

		for _, tag := range record.Tags {
			if token := model.SearchIndexToken(tag); token != "" {
				index = append(index, token)
			}
		}

		slices.Sort(index)
		index = slices.Compact(index)

		if slices.Equal(index, record.Index) {
			continue
		}

		// RULE: Skip a record that was saved since it was read, because its index is already new
		filter := bson.M{"_id": record.ID, "text": record.Text}

		if _, err := collection.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"index": index}}); err != nil {
			return changed, derp.Wrap(err, location, "Updating SearchResult", record.ID)
		}

		changed++
	}

	if err := cursor.Err(); err != nil {
		return changed, derp.Wrap(err, location, "Reading SearchResults")
	}

	return changed, nil
}

// version50SearchQueries rebuilds the index and signature of every saved SearchQuery that has text, and
// returns how many changed
func version50SearchQueries(ctx context.Context, collection *mongo.Collection) (int, error) {

	const location = "queries.upgrades.version50SearchQueries"

	cursor, err := collection.Find(ctx, bson.M{"query": bson.M{"$nin": bson.A{"", nil}}})

	if err != nil {
		return 0, derp.Wrap(err, location, "Finding SearchQueries")
	}

	defer func() { _ = cursor.Close(context.WithoutCancel(ctx)) }()

	changed := 0

	for cursor.Next(ctx) {

		record := model.NewSearchQuery()

		if err := cursor.Decode(&record); err != nil {
			return changed, derp.Wrap(err, location, "Decoding SearchQuery")
		}

		// Read the query again.  MakeSignature removes the tags that this lists twice.
		before := slices.Clone(record.Index)
		signature := record.Signature

		record.Index = make(sliceof.String, 0)
		record.SetQuery(record.Query)
		record.MakeSignature()

		if slices.Equal(before, record.Index) && signature == record.Signature {
			continue
		}

		// A new follower of the same search finds this record by its signature
		update := bson.M{"$set": bson.M{"index": record.Index, "signature": record.Signature}}

		if _, err := collection.UpdateOne(ctx, bson.M{"_id": record.SearchQueryID}, update); err != nil {
			return changed, derp.Wrap(err, location, "Updating SearchQuery", record.SearchQueryID)
		}

		changed++
	}

	if err := cursor.Err(); err != nil {
		return changed, derp.Wrap(err, location, "Reading SearchQueries")
	}

	// Sounds good to me
	return changed, nil
}
