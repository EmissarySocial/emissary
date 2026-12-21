package model

import (
	"encoding/binary"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// mobileNotificationEpoch is the Unix second that mobile notification IDs count from (2025-01-01 UTC)
const mobileNotificationEpoch = 1735689600

// MobileNotificationID turns a Notification's ID into the integer that a mobile push carries
func MobileNotificationID(notificationID primitive.ObjectID) int64 {

	// The creation second, counted from 2025, then the low 22 bits of the ID's counter.
	// This stays under 2^53, which JavaScript apps read exactly, until 2093
	seconds := int64(binary.BigEndian.Uint32(notificationID[0:4])) - mobileNotificationEpoch
	counter := int64(notificationID[9])<<16 | int64(notificationID[10])<<8 | int64(notificationID[11])

	// Pack it all into one number
	return seconds<<22 | (counter & 0x3FFFFF)
}

// MobileNotificationRange returns the first and last Notification IDs that can be created in the second
// that a mobile notification ID names
func MobileNotificationRange(mobileID int64) (primitive.ObjectID, primitive.ObjectID) {

	// The second goes in the first four bytes. The rest are all zeros in the first ID, and all ones in the last
	var first primitive.ObjectID
	binary.BigEndian.PutUint32(first[0:4], uint32((mobileID>>22)+mobileNotificationEpoch)) // #nosec G115 -- fits until 2106

	last := first
	for index := 4; index < len(last); index++ {
		last[index] = 0xFF
	}

	// From dawn to dusk
	return first, last
}
