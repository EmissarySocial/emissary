package asstrict

import (
	"testing"

	"github.com/EmissarySocial/hannibal/property"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestDeepClone_Refused confirms a value that deep cannot copy is an error and a nil value,
// never a copy that still shares it
func TestDeepClone_Refused(t *testing.T) {

	original := Slice[property.Map]{{"channel": make(chan int)}}

	clone, err := deepClone(original)

	require.Error(t, err)
	require.True(t, derp.IsInternal(err))
	require.Equal(t, property.Nil{}, clone)
}

// TestClone_SimpleTypes confirms the types that hold only strings and numbers clone to themselves
func TestClone_SimpleTypes(t *testing.T) {

	values := []property.Value{
		Activity{ID: "https://example.com/activities/1", Type: "Create"},
		Attachment{URL: "https://example.com/file.png", Width: 640},
		Image{Href: "https://example.com/image.png", Height: 480},
		PublicKey{ID: "https://example.com/@alice#main-key", PublicKeyPEM: "PEM"},
		Tag{Name: "#tag", Href: "https://example.com/tags/tag"},
	}

	for _, value := range values {
		clone, err := value.Clone()
		require.NoError(t, err, "cloning %T", value)
		require.Equal(t, value, clone)
	}
}
