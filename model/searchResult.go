package model

import (
	"math/rand/v2"
	"time"

	"github.com/EmissarySocial/hannibal/metadata"
	"github.com/benpate/data/journal"
	"github.com/benpate/geo"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchResult represents a value in the search index
type SearchResult struct {
	SearchResultID  primitive.ObjectID `json:"searchResultId"         bson:"_id"`                    // SearchResultID is the unique identifier for a SearchResult.
	Type            string             `json:"type"                   bson:"type"`                   // Type is the ActivityPub object type (Person, Article, etc)
	URL             string             `json:"url"                    bson:"url"`                    // URL is the URL of the SearchResult.
	AttributedTo    string             `json:"attributedTo,omitempty" bson:"attributedTo,omitempty"` // AttributedTo is the name (or username) of the creator of this SearchResult.
	Name            string             `json:"name"                   bson:"name"`                   // Name is the name of the SearchResult.
	Summary         string             `json:"summary,omitempty"      bson:"summary,omitempty"`      // Summary is a short description of the SearchResult.
	IconURL         string             `json:"iconUrl,omitempty"      bson:"iconUrl,omitempty"`      // IconURL is the URL of the icon for the SearchResult.
	Date            time.Time          `json:"date,omitempty"         bson:"date,omitempty"`         // Date is the datetime related to this SearchResult.
	Location        geo.Point          `json:"location,omitempty"     bson:"location,omitempty"`     // GeoJSON Point (longitude,latitude) related to this SearchResult
	Tags            sliceof.String     `json:"tags,omitempty"         bson:"tags,omitempty"`         // Tags is a machine-readable list of tag values that are associated with this SearchResult.
	Text            string             `json:"text,omitempty"         bson:"text,omitempty"`         // Text is the searchable text of this SearchResult.  It is used to build the index value.
	Index           sliceof.String     `json:"index,omitempty"        bson:"index,omitempty"`        // Index is a list of words (encoded by SearchIndexToken) that are used to index this SearchResult.
	ReIndexDate     int64              `json:"reindexDate"            bson:"reindexDate"`            // Unix epoch SECONDS when this SearchResult should be reindexed (written via time.Now().Add(...).Unix()).
	Rank            int64              `json:"rank"                   bson:"rank"`                   // Rank is the rank of this SearchResult in the search index.
	Shuffle         int64              `json:"shuffle"                bson:"shuffle"`                // Shuffle is a random number used to shuffle the search results.
	Local           bool               `json:"local"                  bson:"local"`                  // Local is true if this SearchResult originates on the local server.  Only local SearchResults will be syndicated to external servers.
	SourceDomain    string             `json:"sourceDomain"           bson:"sourceDomain"`           // SourceDomain is the hostname (without a port) of the server whose content this SearchResult describes.
	ObjectID        primitive.ObjectID `json:"objectId"               bson:"objectId"`               // ObjectID is the local User or Stream that this SearchResult describes.  Zero for a remote SearchResult.
	OwnerID         primitive.ObjectID `json:"ownerId"                bson:"ownerId"`                // OwnerID is the local User who owns the object: the User itself, or a Stream's author.  Zero when nobody does.
	IndexDate       int64              `json:"indexDate"              bson:"indexDate"`              // IndexDate is the Unix epoch SECONDS when this SearchResult was last written by the indexer.
	Labels          metadata.LabelSet  `json:"-"                      bson:"-"`                      // Labels is the viewer's rule verdict for this SearchResult. Per-viewer and display-only, so it is never persisted or serialized.
	journal.Journal `json:"-"                      bson:",inline"`
}

// NewSearchResult returns a fully initialized, empty SearchResult
func NewSearchResult() SearchResult {
	return SearchResult{
		SearchResultID: primitive.NewObjectID(),
		Location:       geo.NewPoint(0, 0),
		Tags:           make(sliceof.String, 0),
		Index:          make(sliceof.String, 0),
		Shuffle:        rand.Int64(), // #nosec G404 -- Shuffle is a randomized sort key, not a secret
	}
}

// ID returns the unique identifier for this SearchResult and
// implements the data.Object interface
func (searchResult SearchResult) ID() string {
	return searchResult.SearchResultID.Hex()
}

// Update copies the indexed values from another SearchResult into this SearchResult, and returns
// TRUE if any of them changed.  Values that Save derives (Index, ReIndexDate, IndexDate) and
// the Shuffle order are not compared or copied.
func (searchResult *SearchResult) Update(other SearchResult) bool {

	changed := false

	if searchResult.Type != other.Type {
		searchResult.Type = other.Type
		changed = true
	}

	if searchResult.URL != other.URL {
		searchResult.URL = other.URL
		changed = true
	}

	if searchResult.AttributedTo != other.AttributedTo {
		searchResult.AttributedTo = other.AttributedTo
		changed = true
	}

	if searchResult.Name != other.Name {
		searchResult.Name = other.Name
		changed = true
	}

	if searchResult.Summary != other.Summary {
		searchResult.Summary = other.Summary
		changed = true
	}

	if searchResult.IconURL != other.IconURL {
		searchResult.IconURL = other.IconURL
		changed = true
	}

	if searchResult.Date != other.Date {
		searchResult.Date = other.Date
		changed = true
	}

	if searchResult.Location != other.Location {
		searchResult.Location = other.Location
		changed = true
	}

	if searchResult.Text != other.Text {
		searchResult.Text = other.Text
		changed = true
	}

	if searchResult.Tags.NotEqual(other.Tags) {
		searchResult.Tags = other.Tags
		changed = true
	}

	if searchResult.Rank != other.Rank {
		searchResult.Rank = other.Rank
		changed = true
	}

	if searchResult.Local != other.Local {
		searchResult.Local = other.Local
		changed = true
	}

	if searchResult.SourceDomain != other.SourceDomain {
		searchResult.SourceDomain = other.SourceDomain
		changed = true
	}

	if searchResult.ObjectID != other.ObjectID {
		searchResult.ObjectID = other.ObjectID
		changed = true
	}

	if searchResult.OwnerID != other.OwnerID {
		searchResult.OwnerID = other.OwnerID
		changed = true
	}

	return changed
}

// Fields returns the database fields required to populate a SearchResult
func (searchResult SearchResult) Fields() []string {
	return []string{
		"type",
		"url",
		"attributedTo",
		"name",
		"iconUrl",
		"summary",
		"date",
		"tags",
		"location",
		"shuffle",
		"createDate",
	}
}

// IsZero returns TRUE if this SearchResult has not been populated
func (searchResult SearchResult) IsZero() bool {

	if searchResult.Type == "" {
		return true
	}

	if searchResult.URL == "" {
		return true
	}

	if searchResult.Name == "" {
		return true
	}

	return false
}

// NotZero returns TRUE if this SearchResult has been populated
func (searchResult SearchResult) NotZero() bool {
	return !searchResult.IsZero()
}
