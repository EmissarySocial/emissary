package model

import (
	"encoding/json"
	"testing"

	"github.com/benpate/data"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Only a WritableDomain can be saved, or used where an AccessLister is required
var _ data.Object = &WritableDomain{}
var _ AccessLister = &WritableDomain{}

// newWritableDomainFixture returns a WritableDomain with a value in every field a document stores,
// including the journal, so a round trip has something to lose.
func newWritableDomainFixture() WritableDomain {

	writableDomain := NewWritableDomain()
	writableDomain.Domain = newDomainCloneFixture()
	writableDomain.Hostname = "example.com"
	writableDomain.IconID = primitive.NewObjectID()
	writableDomain.PrivateKey = "-----BEGIN PRIVATE KEY-----"
	writableDomain.DatabaseVersion = 35
	writableDomain.CreateDate = 1700000000000
	writableDomain.UpdateDate = 1700000001000
	writableDomain.Note = "Stored"
	writableDomain.Revision = 7

	return writableDomain
}

// A read-only Domain cannot be saved: it lacks the journal half of data.Object.
func TestDomain_IsNotADataObject(t *testing.T) {

	_, ok := any(&Domain{}).(data.Object)
	require.False(t, ok, "a *Domain must not satisfy data.Object")

	_, ok = any(&Domain{}).(AccessLister)
	require.False(t, ok, "a *Domain must not satisfy AccessLister")
}

// The stored document keeps the shape it had when the journal was embedded in Domain: every field
// at the top level, with no "domain" or "journal" subdocument.
func TestWritableDomain_StoresAFlatDocument(t *testing.T) {

	encoded, err := bson.Marshal(newWritableDomainFixture())
	require.NoError(t, err)

	document := bson.M{}
	require.NoError(t, bson.Unmarshal(encoded, &document))

	require.NotContains(t, document, "domain")
	require.NotContains(t, document, "journal")
	require.Contains(t, document, "_id")
	require.Contains(t, document, "label")
	require.Contains(t, document, "privateKey")
	require.Contains(t, document, "createDate")
	require.Contains(t, document, "signature")
	require.Equal(t, "example.com", document["hostname"])
	require.Equal(t, int64(7), document["signature"])
}

// A document in the stored shape decodes into a WritableDomain and encodes back to the same document.
func TestWritableDomain_RoundTripsTheStoredDocument(t *testing.T) {

	original := newWritableDomainFixture()

	encoded, err := bson.Marshal(original)
	require.NoError(t, err)

	decoded := NewWritableDomain()
	require.NoError(t, bson.Unmarshal(encoded, &decoded))
	require.Equal(t, original, decoded)

	reencoded, err := bson.Marshal(decoded)
	require.NoError(t, err)
	require.Equal(t, encoded, reencoded)
}

// The journal never leaves the server: JSON carries the Domain's fields flat and nothing from the journal.
func TestWritableDomain_JSONOmitsTheJournal(t *testing.T) {

	encoded, err := json.Marshal(newWritableDomainFixture())
	require.NoError(t, err)

	document := mapof.NewAny()
	require.NoError(t, json.Unmarshal(encoded, &document))

	require.NotContains(t, document, "domain")
	require.NotContains(t, document, "journal")
	require.NotContains(t, document, "createDate")
	require.NotContains(t, document, "signature")
	require.NotContains(t, document, "privateKey")
	require.Equal(t, "example.com", document["hostname"])
}

// The stamped host belongs to one server's configuration, so neither BSON nor JSON carries it
func TestWritableDomain_HostIsNeverStored(t *testing.T) {

	writableDomain := newWritableDomainFixture()
	writableDomain.SetHost("http://example.com:9999")

	encodedBSON, err := bson.Marshal(writableDomain)
	require.NoError(t, err)
	require.NotContains(t, string(encodedBSON), "9999")

	encodedJSON, err := json.Marshal(writableDomain)
	require.NoError(t, err)
	require.NotContains(t, string(encodedJSON), "9999")

	decoded := NewWritableDomain()
	require.NoError(t, bson.Unmarshal(encodedBSON, &decoded))
	require.Equal(t, "https://example.com", decoded.Host())
}

// The constructor starts from NewDomain, so every map and slice is allocated and the journal is blank.
func TestNewWritableDomain(t *testing.T) {

	writableDomain := NewWritableDomain()

	require.Equal(t, NewDomain(), writableDomain.Domain)
	require.True(t, writableDomain.IsNew())
}

// TestWritableDomain_Clone pins that a clone copies the Domain and the Journal, and that an
// edit to the clone's top-level maps or journal never reaches the original
func TestWritableDomain_Clone(t *testing.T) {

	original := newWritableDomainFixture()
	clone := original.Clone()

	require.Equal(t, original, clone)

	clone.Note = "Edited"
	clone.UpdateDate = 1
	clone.Data["edited"] = "edited"
	clone.Connections["edited"] = Connection{ProviderID: "edited"}

	require.Equal(t, "Stored", original.Note)
	require.Equal(t, int64(1700000001000), original.UpdateDate)
	require.NotContains(t, original.Data, "edited")
	require.NotContains(t, original.Connections, "edited")
}

// The schema setters write through to the embedded Domain
func TestWritableDomain_SetString(t *testing.T) {

	writableDomain := NewWritableDomain()
	iconID := primitive.NewObjectID()

	require.True(t, writableDomain.SetString("iconId", iconID.Hex()))
	require.Equal(t, iconID, writableDomain.IconID)

	require.True(t, writableDomain.SetString("iconId", ""))
	require.True(t, writableDomain.IconID.IsZero())

	require.True(t, writableDomain.SetString("mlsGroupIds", "a,b"))
	require.Equal(t, []string{"a", "b"}, []string(writableDomain.MLSGroupIDs))

	// Virtual fields accept a write without storing it
	require.True(t, writableDomain.SetString("iconUrl", "https://example.com"))
	require.True(t, writableDomain.SetString("imageUrl", "https://example.com"))

	require.False(t, writableDomain.SetString("iconId", "not-an-object-id"))
	require.False(t, writableDomain.SetString("no-such-field", "value"))
}

// The pointer getter reaches the embedded Domain's fields, so a write through it lands on the record
func TestWritableDomain_GetPointer(t *testing.T) {

	writableDomain := NewWritableDomain()

	pointer, ok := writableDomain.GetPointer("label")
	require.True(t, ok)

	label, ok := pointer.(*string)
	require.True(t, ok)
	*label = "Written"
	require.Equal(t, "Written", writableDomain.Label)

	_, ok = writableDomain.GetPointer("no-such-field")
	require.False(t, ok)
}
