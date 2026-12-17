package consumer

import (
	"encoding/binary"

	"github.com/EmissarySocial/emissary/model"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// mobilePushPayload is the JSON that mobile apps decrypt and decode: Mastodon's push payload
type mobilePushPayload struct {
	AccessToken      string `json:"access_token"`
	NotificationID   int64  `json:"notification_id"`
	NotificationType string `json:"notification_type"`
	PreferredLocale  string `json:"preferred_locale"`
	Icon             string `json:"icon,omitempty"`
	Title            string `json:"title"`
	Body             string `json:"body"`
}

// newMobilePushPayload builds the mobile app payload for a Notification
func newMobilePushPayload(notification *model.Notification) mobilePushPayload {

	// RULE: Clients decode notification_id as an integer and Emissary's IDs are hex, so this sends a
	// number made from the ID itself. access_token stays empty: Emissary does not keep the bearer token.
	return mobilePushPayload{
		NotificationID:   mobileNotificationID(notification.NotificationID),
		NotificationType: notification.MastodonType(),
		PreferredLocale:  "en",
		Icon:             notification.Actor.IconURL,
		Title:            notificationTitle(notification),
		Body:             notification.ObjectSummary,
	}
}

// mobileNotificationID turns a Notification's ID into a distinct integer: its creation second, then
// the low 22 bits of its counter. It stays under 2^53, so apps written in JavaScript read it exactly.
func mobileNotificationID(id primitive.ObjectID) int64 {

	seconds := int64(binary.BigEndian.Uint32(id[0:4]))
	counter := int64(id[9])<<16 | int64(id[10])<<8 | int64(id[11])

	return seconds<<22 | (counter & 0x3FFFFF)
}
