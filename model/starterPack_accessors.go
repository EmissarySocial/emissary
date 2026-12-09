package model

import (
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// StarterPackSchema returns a validating schema for the StarterPack fields that an admin edits
func StarterPackSchema() schema.Element {
	return schema.Object{
		Properties: schema.ElementMap{
			"starterPackId": schema.String{Format: "objectId"},
			"url":           schema.String{Format: "url", MaxLength: 1024, Required: true},
			"interests":     schema.String{MaxLength: 512},
			"rank":          schema.Integer{},
		},
	}
}

// GetPointer returns a pointer to the named property. Implements schema.PointerGetter.
func (starterPack *StarterPack) GetPointer(name string) (any, bool) {

	switch name {

	case "url":
		return &starterPack.URL, true

	case "rank":
		return &starterPack.Rank, true
	}

	return nil, false
}

// GetStringOK returns the named property. Implements schema.StringGetter.
func (starterPack StarterPack) GetStringOK(name string) (string, bool) {

	switch name {

	case "starterPackId":
		return starterPack.StarterPackID.Hex(), true

	case "interests":
		return starterPack.Interests, true
	}

	return "", false
}

// SetString writes the named property. Implements schema.StringSetter.
func (starterPack *StarterPack) SetString(name string, value string) bool {

	switch name {

	case "starterPackId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			starterPack.StarterPackID = objectID
			return true
		}

	// Interests also update their normalized values, so the two never disagree
	case "interests":
		starterPack.SetInterests(value)
		return true
	}

	return false
}
