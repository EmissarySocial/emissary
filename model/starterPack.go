package model

import (
	"slices"
	"strings"

	"github.com/benpate/data/journal"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// StarterPack is a list of Fediverse accounts that an admin offers to new Users.  It is copied
// from a remote ActivityPub Collection (such as a fedidevs.com starter pack) by a background sync.
type StarterPack struct {
	StarterPackID  primitive.ObjectID                 `json:"starterPackId"  bson:"_id"`            // Unique ID of this StarterPack
	URL            string                             `json:"url"            bson:"url"`            // Address of the remote ActivityPub Collection, as the admin pasted it
	Interests      string                             `json:"interests"      bson:"interests"`      // Interests as the admin typed them, separated by spaces or commas
	InterestValues sliceof.String                     `json:"interestValues" bson:"interestValues"` // Normalized interests (ToToken), matched against followed tags
	Rank           int                                `json:"rank"           bson:"rank"`           // Sort order, lowest first
	Name           string                             `json:"name"           bson:"name"`           // Title of the Collection
	Summary        string                             `json:"summary"        bson:"summary"`        // Description of the Collection, as plain text
	AuthorID       string                             `json:"authorId"       bson:"authorId"`       // Actor URL of the person who made the Collection
	AuthorName     string                             `json:"authorName"     bson:"authorName"`     // Display name of that person
	AuthorUsername string                             `json:"authorUsername" bson:"authorUsername"` // @username@host of that person
	Accounts       sliceof.Object[StarterPackAccount] `json:"accounts"       bson:"accounts"`       // Accounts in the Collection, from the last good sync
	SyncDate       int64                              `json:"syncDate"       bson:"syncDate"`       // Unix time of the last good sync, or zero
	SyncError      string                             `json:"syncError"      bson:"syncError"`      // Why the last sync failed, or empty when it worked

	journal.Journal `json:"-" bson:",inline"`
}

// StarterPackAccount is one account listed in a StarterPack
type StarterPackAccount struct {
	ActorID  string `json:"actorId"  bson:"actorId"`  // Actor URL, which is what gets followed
	Name     string `json:"name"     bson:"name"`     // Display name
	Username string `json:"username" bson:"username"` // @username@host
	IconURL  string `json:"iconUrl"  bson:"iconUrl"`  // Avatar image
}

// NewStarterPack returns a fully initialized StarterPack
func NewStarterPack() StarterPack {
	return StarterPack{
		StarterPackID:  primitive.NewObjectID(),
		InterestValues: sliceof.NewString(),
		Accounts:       sliceof.NewObject[StarterPackAccount](),
	}
}

// ID returns the unique identifier for this StarterPack, implementing the data.Object interface
func (starterPack StarterPack) ID() string {
	return starterPack.StarterPackID.Hex()
}

// Title returns the StarterPack's name, or its URL before the first sync
func (starterPack StarterPack) Title() string {
	if starterPack.Name != "" {
		return starterPack.Name
	}
	return starterPack.URL
}

// SourceHostname returns the hostname of the website that publishes this StarterPack
func (starterPack StarterPack) SourceHostname() string {
	return strings.TrimPrefix(uri.Hostname(starterPack.URL), "www.")
}

// AccountCount returns the number of accounts saved from the last good sync
func (starterPack StarterPack) AccountCount() int {
	return len(starterPack.Accounts)
}

// PreviewAccounts returns the first accounts in this StarterPack, up to the provided count
func (starterPack StarterPack) PreviewAccounts(count int) sliceof.Object[StarterPackAccount] {
	return starterPack.Accounts[:min(count, len(starterPack.Accounts))]
}

// ActorIDs returns the Actor URL of every account in this StarterPack
func (starterPack StarterPack) ActorIDs() []string {

	result := make([]string, 0, len(starterPack.Accounts))

	for _, account := range starterPack.Accounts {
		result = append(result, account.ActorID)
	}

	return result
}

// IsLocal returns TRUE if this is the collection of local Users, which is built on demand and never saved
func (starterPack StarterPack) IsLocal() bool {
	return starterPack.StarterPackID.IsZero()
}

// IsSynced returns TRUE if this StarterPack has been copied from its remote server at least once
func (starterPack StarterPack) IsSynced() bool {
	return starterPack.SyncDate > 0
}

// SetInterests stores the interests that an admin typed, along with their normalized values
func (starterPack *StarterPack) SetInterests(value string) {
	starterPack.Interests = value
	starterPack.InterestValues = ParseInterests(value)
}

// ParseInterests splits a list of interests on spaces and commas into unique, normalized values.
// A leading # is optional, so "#Tech, music" and "tech #Music" mean the same thing.
func ParseInterests(value string) sliceof.String {

	result := sliceof.NewString()

	words := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t'
	})

	for _, word := range words {
		if token := ToToken(strings.TrimLeft(word, "#")); token != "" && !slices.Contains(result, token) {
			result = append(result, token)
		}
	}

	// Two birds, one comma
	return result
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this StarterPack. It is part of the AccessLister interface
func (starterPack *StarterPack) State() string {
	return "default"
}

// IsAuthor returns FALSE, since no User authors a StarterPack.
// It is part of the AccessLister interface
func (starterPack *StarterPack) IsAuthor(authorID primitive.ObjectID) bool {
	return false
}

// IsMyself returns FALSE, since a StarterPack never represents a User.
// It is part of the AccessLister interface
func (starterPack *StarterPack) IsMyself(userID primitive.ObjectID) bool {
	return false
}

// RolesToGroupIDs returns the Group IDs that grant the requested roles. It is part of the AccessLister interface
func (starterPack *StarterPack) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(primitive.NilObjectID, roleIDs...)
}

// RolesToPrivilegeIDs returns the Privileges that grant the requested roles. It is part of the AccessLister interface
func (starterPack *StarterPack) RolesToPrivilegeIDs(roleIDs ...string) Permissions {
	return NewPermissions()
}
