package model

import (
	"strings"

	"github.com/EmissarySocial/emissary/tools/random"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// authorizationCodeSecretBytes is the entropy, in bytes, of an authorization code's secret
const authorizationCodeSecretBytes = 32

// InitCode mints this grant's single-use authorization code, and keeps only the hash of its secret
func (token *OAuthUserToken) InitCode() error {

	value, err := random.GenerateBytes(authorizationCodeSecretBytes)

	if err != nil {
		return derp.Wrap(err, "model.OAuthUserToken.InitCode", "Generating random bytes")
	}

	// The secret is hashed the same way as a refresh secret, so one constant-time compare checks both
	secret := random.Base64URLEncode(value)
	token.CodeHash = hashRefreshSecret(secret)
	token.code = BuildAuthorizationCode(token.OAuthUserTokenID, secret)

	return nil
}

// Code returns the authorization code minted by InitCode, or an empty string for a grant loaded from the database
func (token OAuthUserToken) Code() string {
	return token.code
}

// MatchCode returns TRUE if the secret is this grant's authorization code secret.  A grant with no code matches nothing.
func (token OAuthUserToken) MatchCode(secret string) bool {
	return refreshHashMatches(token.CodeHash, secret)
}

// BuildAuthorizationCode assembles the client-facing authorization code: "<grantID hex>.<secret>"
func BuildAuthorizationCode(grantID primitive.ObjectID, secret string) string {
	return grantID.Hex() + "." + secret
}

// ParseAuthorizationCode splits a client-supplied authorization code into the grant ID and the secret
func ParseAuthorizationCode(code string) (primitive.ObjectID, string, error) {

	const location = "model.ParseAuthorizationCode"

	// RULE: A code is two dot-separated parts
	grantHex, secret, found := strings.Cut(code, ".")

	if !found {
		return primitive.NilObjectID, "", derp.BadRequest(location, "Malformed code")
	}

	// RULE: The secret is base64url, so it is present and holds no "."
	if (secret == "") || strings.Contains(secret, ".") {
		return primitive.NilObjectID, "", derp.BadRequest(location, "Malformed code secret")
	}

	// RULE: The first part is the grant's ObjectID
	grantID, err := primitive.ObjectIDFromHex(grantHex)

	if err != nil {
		return primitive.NilObjectID, "", derp.BadRequest(location, "Malformed code grant ID")
	}

	return grantID, secret, nil
}
