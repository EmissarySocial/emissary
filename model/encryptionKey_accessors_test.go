package model

import (
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestEncryptionKey_Accessors confirms that every property in the schema reads back what was set
func TestEncryptionKey_Accessors(t *testing.T) {

	encryptionKeyID := primitive.NewObjectID().Hex()
	parentID := primitive.NewObjectID().Hex()
	publicPEM := "-----BEGIN PUBLIC KEY-----\nAAAA\nBBBB\n-----END PUBLIC KEY-----\n"

	values := map[string]string{
		"encryptionKeyId": encryptionKeyID,
		"parentId":        parentID,
		"parentType":      EncryptionKeyTypeStream,
		"algorithm":       EncryptionKeyAlgorithmEd25519,
		"encoding":        EncryptionKeyEncodingVault,
		"publicPEM":       publicPEM,
	}

	encryptionKey := NewEncryptionKey()
	keySchema := schema.New(EncryptionKeySchema())

	// RULE: Every schema property has accessors, and the PEM keeps its line breaks
	for name, value := range values {
		require.NoError(t, keySchema.Set(&encryptionKey, name, value), name)

		actual, err := keySchema.Get(&encryptionKey, name)
		require.NoError(t, err, name)
		require.Equal(t, value, actual, name)
	}

	require.Len(t, EncryptionKeySchema().(schema.Object).Properties, len(values))

	_, err := keySchema.Validate(&encryptionKey)
	require.NoError(t, err)
}

// TestEncryptionKey_Accessors_Refused confirms what the accessors and the schema turn away
func TestEncryptionKey_Accessors_Refused(t *testing.T) {

	encryptionKey := NewEncryptionKey()
	encryptionKey.PrivatePEM = "secret-value"
	original := encryptionKey.EncryptionKeyID

	// RULE: The private half is not reachable by name
	_, exists := encryptionKey.GetStringOK("privatePEM")
	require.False(t, exists)
	require.False(t, encryptionKey.SetString("privatePEM", "other"))
	require.Equal(t, "secret-value", encryptionKey.PrivatePEM)

	// An ID that is not an ObjectID changes nothing
	require.False(t, encryptionKey.SetString("encryptionKeyId", "not-an-id"))
	require.False(t, encryptionKey.SetString("parentId", "not-an-id"))
	require.Equal(t, original, encryptionKey.EncryptionKeyID)

	_, exists = encryptionKey.GetStringOK("unknown")
	require.False(t, exists)
	require.False(t, encryptionKey.SetString("unknown", "value"))

	// RULE: A key with no algorithm does not validate
	encryptionKey.ParentID = primitive.NewObjectID()
	encryptionKey.ParentType = EncryptionKeyTypeUser
	encryptionKey.Encoding = EncryptionKeyEncodingVault
	encryptionKey.PublicPEM = "public"
	keySchema := schema.New(EncryptionKeySchema())

	_, err := keySchema.Validate(&encryptionKey)
	require.Error(t, err)

	encryptionKey.Algorithm = EncryptionKeyAlgorithmRSA

	_, err = keySchema.Validate(&encryptionKey)
	require.NoError(t, err)
}
