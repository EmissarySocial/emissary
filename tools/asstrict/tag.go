package asstrict

import (
	"github.com/EmissarySocial/hannibal/property"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/mapof"
)

// Tag is a strictly-typed representation of an ActivityStreams Tag, such as a Hashtag or Mention
type Tag struct {
	Type string `json:"type" bson:"type"`
	Href string `json:"href" bson:"href"`
	Name string `json:"name" bson:"name"`
	Icon string `json:"icon,omitempty" bson:"icon,omitempty"` // Image URL of a custom Emoji (empty for other tag types)
}

// NewTag converts an arbitrary value into a strictly-typed Tag
func NewTag(value any) Tag {
	var object mapof.Any = convert.MapOfAny(value)

	return Tag{
		Type: object.GetString(vocab.PropertyType),
		Href: object.GetString(vocab.PropertyHref),
		Name: object.GetString(vocab.PropertyName),
		Icon: object.GetString(vocab.PropertyIcon),
	}
}

// Get returns a value of the given property
func (tag Tag) Get(name string) property.Value {

	switch name {

	case "type":
		return property.String(tag.Type)

	case "href":
		return property.String(tag.Href)

	case "name":
		return property.String(tag.Name)

	case "icon":
		if tag.Icon == "" {
			return property.Nil{}
		}

		return property.String(tag.Icon)
	}

	return property.Nil{}
}

// Set returns the value with the given property set
func (tag Tag) Set(name string, value any) property.Value {

	switch name {

	case "type":
		tag.Type = convert.String(value)

	case "href":
		tag.Href = convert.String(value)

	case "name":
		tag.Name = convert.String(value)

	case "icon":
		tag.Icon = convert.String(value)
	}

	return tag
}

// Head returns the first value in a slices, or the value itself if it is not a slice
func (tag Tag) Head() property.Value {
	return tag
}

// Tail returns all values in a slice except the first
func (tag Tag) Tail() property.Value {
	return property.Nil{}
}

// Len returns the number of elements in the value
func (tag Tag) Len() int {
	return 1
}

// IsNil returns TRUE if the value is empty
func (tag Tag) IsNil() bool {
	return false
}

// Map returns the map representation of this value
func (tag Tag) Map() map[string]any {

	result := map[string]any{
		vocab.PropertyType: tag.Type,
		vocab.PropertyHref: tag.Href,
		vocab.PropertyName: tag.Name,
	}

	if tag.Icon != "" {
		result[vocab.PropertyIcon] = tag.Icon
	}

	return result
}

// Raw returns the raw, unwrapped value being stored
func (tag Tag) Raw() any {
	return tag
}

// Clone returns a copy of this value, which holds nothing that can be shared.
func (tag Tag) Clone() (property.Value, error) {
	return tag, nil
}
