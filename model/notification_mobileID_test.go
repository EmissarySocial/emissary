package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestMobileNotificationID confirms that the number fits JavaScript until 2093, and that its range
// holds the Notification it was made from
func TestMobileNotificationID(t *testing.T) {

	// Step 1: Today's IDs, and those of 2093, stay under 2^53
	now := primitive.NewObjectID()
	require.Positive(t, MobileNotificationID(now))

	late := primitive.NewObjectIDFromTimestamp(time.Date(2093, time.January, 1, 0, 0, 0, 0, time.UTC))
	require.Less(t, MobileNotificationID(late), int64(1)<<53, "JavaScript apps read it exactly")

	// Step 2: A later Notification gets a larger number
	later := primitive.NewObjectIDFromTimestamp(time.Now().Add(time.Hour))
	require.Greater(t, MobileNotificationID(later), MobileNotificationID(now))

	// Step 3: The range of a Notification's number holds that Notification
	first, last := MobileNotificationRange(MobileNotificationID(now))
	require.LessOrEqual(t, first.Hex(), now.Hex())
	require.GreaterOrEqual(t, last.Hex(), now.Hex())
	require.Equal(t, now.Timestamp(), first.Timestamp(), "the range is one second")
	require.Equal(t, now.Timestamp(), last.Timestamp())

	// See you in 2093
}
