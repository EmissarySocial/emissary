package model

import (
	"time"

	"github.com/benpate/data/journal"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SigninAttempt logs one signin attempt, counted toward the lockout of the account its Key names.
type SigninAttempt struct {
	SigninAttemptID primitive.ObjectID                      `json:"signinAttemptId" bson:"_id"`
	Key             string                                  `json:"key"             bson:"key"`       // Lockout counter this attempt counts toward (see service.SterankoSigninService)
	Username        string                                  `json:"username"        bson:"username"`  // Login as it was typed (forensics only; the lockout counts by Key)
	IPAddress       string                                  `json:"ipAddress"       bson:"ipAddress"` // Resolved client IP that made the attempt (forensics; the lockout window counts by Key across all IPs)
	UserAgent       string                                  `json:"userAgent"       bson:"userAgent"` // User-Agent header of the attempt (forensics only)
	ExpiresAt       time.Time                               `json:"-"               bson:"expiresAt"` // When MongoDB deletes this attempt, whether or not its counter is pruned
	journal.Journal `json:"-"               bson:",inline"` // Embedded journal fields for tracking creation and updates
}

// NewSigninAttempt returns a SigninAttempt that counts toward the provided key, recording the
// login as typed, and the resolved client IP and User-Agent of the request that made it.
func NewSigninAttempt(key string, username string, ipAddress string, userAgent string) SigninAttempt {
	return SigninAttempt{
		SigninAttemptID: primitive.NewObjectID(),
		Key:             key,
		Username:        username,
		IPAddress:       ipAddress,
		UserAgent:       userAgent,
		ExpiresAt:       time.Now().Add(SigninAttemptRetention),
	}
}

// ID returns the primary key of this SigninAttempt, as a string
func (signinAttempt SigninAttempt) ID() string {
	return signinAttempt.SigninAttemptID.Hex()
}
