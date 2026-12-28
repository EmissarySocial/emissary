package model

import (
	"time"

	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// UsernameMaxLength is the most characters a User's username can hold
const UsernameMaxLength = 32

// UserSchema returns the rosetta schema that describes a User
func UserSchema() schema.Element {

	return schema.Object{
		Properties: schema.ElementMap{
			"userId":                 schema.String{Format: "objectId"},
			"mapIds":                 schema.Object{Wildcard: schema.String{MaxLength: 256}},
			"groupIds":               id.SliceSchema(),
			"iconId":                 schema.String{Format: "objectId"},
			"imageId":                schema.String{Format: "objectId"},
			"iconUrl":                schema.String{Format: "url"}, // This is my first attempt at a "virtual field"
			"imageUrl":               schema.String{Format: "url"}, // This is my first attempt at a "virtual field"
			"displayName":            schema.String{MaxLength: 64, Format: "no-html", Required: true},
			"statusMessage":          schema.String{Format: "text", MaxLength: 8192},
			"location":               schema.String{Format: "text", MaxLength: 64},
			"links":                  schema.Array{Items: PersonLinkSchema(), MaxLength: 6},
			"profileUrl":             schema.String{Format: "url"},
			"emailAddress":           schema.String{Format: "email", Required: true},
			"username":               schema.String{MaxLength: UsernameMaxLength, Format: "username", Required: true},
			"locale":                 schema.String{},
			"signupNote":             schema.String{MaxLength: 256},
			"stateId":                schema.String{},
			"inboxTemplate":          schema.String{MaxLength: 128},
			"outboxTemplate":         schema.String{MaxLength: 128},
			"hashtags":               schema.Array{Items: schema.String{Format: "token"}},
			"notificationChannels":   schema.Array{Items: schema.String{Enum: AllNotificationChannels()}},
			"notificationEmailHours": schema.Integer{Enum: NotificationEmailHours()},
			"data":                   schema.Object{Wildcard: schema.String{MaxLength: 4096}},
			"movedTo":                schema.String{Format: "url"},
			"followerCount":          schema.Integer{},
			"followingCount":         schema.Integer{},
			"ruleCount":              schema.Integer{},
			"isPublic":               schema.Boolean{},
			"isBridgeBluesky":        schema.Boolean{},
			"isOwner":                schema.Boolean{},
			"isPrimary":              schema.Boolean{},
			"isIndexable":            schema.Boolean{},
		},
	}
}

// userDataMaxLength is the longest value that any key in a User's `data` map may hold
const userDataMaxLength = 4096

// UserSchemaForTemplate returns UserSchema plus the string rules that an outbox Template declares
// for keys in the User's `data` map. Every other field keeps the rules in UserSchema.
func UserSchemaForTemplate(templateSchema schema.Schema) schema.Element {

	result, _ := UserSchema().(schema.Object)

	// Find the `data` object that the Template declares, if any
	templateObject, isObject := templateSchema.Element.(schema.Object)

	if !isObject {
		return result
	}

	templateData, isObject := templateObject.Properties["data"].(schema.Object)

	if !isObject {
		return result
	}

	// RULE: Data holds only strings, so only String rules apply, each capped at userDataMaxLength
	data, _ := result.Properties["data"].(schema.Object)
	data.Properties = make(schema.ElementMap, len(templateData.Properties))

	for name, element := range templateData.Properties {

		stringElement, isString := element.(schema.String)

		if !isString {
			continue
		}

		if (stringElement.MaxLength == 0) || (stringElement.MaxLength > userDataMaxLength) {
			stringElement.MaxLength = userDataMaxLength
		}

		data.Properties[name] = stringElement
	}

	result.Properties["data"] = data
	return result
}

/*********************************
 * Getter/Setter Interfaces
 *********************************/

// GetPointer returns a pointer to the named property. Implements schema.PointerGetter.
func (user *User) GetPointer(name string) (any, bool) {

	switch name {

	case "groupIds":
		return &user.GroupIDs, true

	case "mapIds":
		return &user.MapIDs, true

	case "links":
		return &user.Links, true

	case "isOwner":
		return &user.IsOwner, true

	case "isPrimary":
		return &user.IsPrimary, true

	case "isPublic":
		return &user.IsPublic, true

	case "followerCount":
		return &user.FollowerCount, true

	case "followingCount":
		return &user.FollowingCount, true

	case "ruleCount":
		return &user.RuleCount, true

	case "displayName":
		return &user.DisplayName, true

	case "stateId":
		return &user.StateID, true

	case "statusMessage":
		return &user.StatusMessage, true

	case "location":
		return &user.Location, true

	case "emailAddress":
		return &user.EmailAddress, true

	case "username":
		return &user.Username, true

	case "locale":
		return &user.Locale, true

	case "signupNote":
		return &user.SignupNote, true

	case "profileUrl":
		return &user.ProfileURL, true

	case "inboxTemplate":
		return &user.InboxTemplate, true

	case "outboxTemplate":
		return &user.OutboxTemplate, true

	case "data":
		return &user.Data, true

	case "movedTo":
		return &user.MovedTo, true

	case "hashtags":
		return &user.Hashtags, true

	case "notificationChannels":
		return &user.NotificationChannels, true

	default:
		return nil, false
	}
}

// GetStringOK returns the named property. Implements schema.StringGetter.
func (user *User) GetStringOK(name string) (string, bool) {
	switch name {

	case "userId":
		return user.UserID.Hex(), true

	case "iconId":
		return user.IconID.Hex(), true

	case "imageId":
		return user.ImageID.Hex(), true

	case "iconUrl":
		return user.ActivityPubIconURL(), true

	case "imageUrl":
		return user.ActivityPubImageURL(), true

	default:
		return "", false
	}
}

// GetBoolOK returns the named property. Implements schema.BoolGetter.
func (user *User) GetBoolOK(name string) (bool, bool) {

	switch name {

	case "isBridgeBluesky":
		return user.IsBridgeBluesky.Value(), true

	case "isIndexable":
		return user.IsIndexable.Value(), true

	default:
		return false, false
	}
}

// SetString writes the named property. Implements schema.StringSetter.
func (user *User) SetString(name string, value string) bool {

	switch name {

	case "userId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			user.UserID = objectID
			return true
		}

	case "iconId":

		if value == "" {
			user.IconID = primitive.NilObjectID
			return true
		}

		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			user.IconID = objectID
			return true
		}

	case "imageId":

		if value == "" {
			user.ImageID = primitive.NilObjectID
			return true
		}

		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			user.ImageID = objectID
			return true
		}

	case "iconUrl":
		return true // Fail silently, but do not set iconUrl from this string

	case "imageUrl":
		return true // Fail silently, but do not set imageUrl from this string

	}

	return false
}

// GetIntOK reads the named property. Implements schema.IntGetter.
func (user *User) GetIntOK(name string) (int, bool) {

	switch name {

	case "notificationEmailHours":
		return user.NotificationEmailHours, true
	}

	return 0, false
}

// SetInt writes the named property. Implements schema.IntSetter.
func (user *User) SetInt(name string, value int) bool {

	switch name {

	case "notificationEmailHours":
		user.setNotificationEmailHours(value, time.Now().UnixMilli())
		return true
	}

	return false
}

// setNotificationEmailHours changes how long this User's notifications stay unread before an email
func (user *User) setNotificationEmailHours(hours int, nowMillis int64) {

	// RULE: Switching email on starts the clock now, so the unread backlog causes no email
	if (user.NotificationEmailHours == 0) && (hours != 0) {
		user.NotificationEmailDate = nowMillis
	}

	user.NotificationEmailHours = hours
}

// SetBool writes the named property. Implements schema.BoolSetter.
func (user *User) SetBool(name string, value bool) bool {

	switch name {

	case "isBridgeBluesky":
		user.IsBridgeBluesky.Set(value)
		return true

	case "isIndexable":
		user.IsIndexable.Set(value)
		return true
	}

	return false
}
