package consumer

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// TestNotificationTitle pins the Web Push title for every Notification type
func TestNotificationTitle(t *testing.T) {

	table := map[string]string{
		model.NotificationTypeDirect:   "Bob sent you a message",
		model.NotificationTypeMention:  "Bob mentioned you",
		model.NotificationTypeReply:    "Bob replied to you",
		model.NotificationTypeQuote:    "Bob quoted your post",
		model.NotificationTypeLike:     "Bob liked your post",
		model.NotificationTypeDislike:  "Bob disliked your post",
		model.NotificationTypeAnnounce: "Bob boosted your post",
		model.NotificationTypeFollow:   "Bob followed you",
		"BOGUS":                        "Bob",
	}

	for notificationType, expected := range table {
		notification := model.NewNotification()
		notification.Type = notificationType
		notification.Actor.Name = "Bob"
		require.Equal(t, expected, notificationTitle(&notification), notificationType)
	}
}

// TestNotificationURL_Quote pins that a quote opens the notifications page, where its Reject button is
func TestNotificationURL_Quote(t *testing.T) {

	notification := model.NewNotification()
	notification.Type = model.NotificationTypeQuote
	notification.ObjectURL = "https://remote.example/users/bob/statuses/1"

	require.Equal(t, "https://local.example/@me/notifications", notificationURL("https://local.example", &notification))
}

// hndPushFixture holds one User's Notification and push subscriptions in a throwaway database,
// and a push service that answers each endpoint by its path
type hndPushFixture struct {
	server       *hndServer
	database     *mongo.Database
	session      data.Session
	userID       primitive.ObjectID
	notification model.Notification
	pushService  *httptest.Server
	mutex        sync.Mutex
	requests     []*http.Request
	bodies       [][]byte
	reports      *hndReporter
}

// hndNewPushFixture stores an unread like for a new User on a local domain, which may reach a loopback push service
func hndNewPushFixture(t *testing.T) *hndPushFixture {

	t.Helper()

	database := hndNewDatabase(t)

	fixture := &hndPushFixture{
		server:   hndNewServer(t, "localhost"),
		database: database,
		session:  hndNewSession(t, database),
		userID:   primitive.NewObjectID(),
		reports:  hndCaptureReports(t),
	}

	// The push service answers with the status code that the endpoint's path names
	fixture.pushService = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {

		body, _ := io.ReadAll(request.Body)

		fixture.mutex.Lock()
		fixture.requests = append(fixture.requests, request)
		fixture.bodies = append(fixture.bodies, body)
		fixture.mutex.Unlock()

		statusCode, err := strconv.Atoi(strings.Trim(request.URL.Path, "/"))

		if err != nil {
			statusCode = http.StatusCreated
		}

		writer.WriteHeader(statusCode)
		_, _ = writer.Write([]byte(`{"reason":"test"}`))
	}))
	t.Cleanup(fixture.pushService.Close)

	// The Domain record holds the VAPID keys that both push services sign with
	privateKey, publicKey, err := webpush.GenerateVAPIDKeys()
	require.NoError(t, err)

	domain := model.NewWritableDomain()
	domain.Data = mapof.String{"vapidPublicKey": publicKey, "vapidPrivateKey": privateKey}
	require.NoError(t, fixture.session.Collection("Domain").Save(&domain, "seed"))

	fixture.notification = hndNotification(model.NotificationTypeLike)
	fixture.notification.UserID = fixture.userID
	fixture.notification.CreateDate = 0
	require.NoError(t, fixture.session.Collection("Notification").Save(&fixture.notification, "seed"))

	return fixture
}

// subscribe stores one push subscription for the fixture's User, whose push service answers with statusCode
func (fixture *hndPushFixture) subscribe(t *testing.T, statusCode int, format string) string {

	t.Helper()

	// A browser's keys: an uncompressed P-256 point, and sixteen random bytes
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)

	auth := make([]byte, 16)
	_, err = rand.Read(auth)
	require.NoError(t, err)

	subscription := model.NewPushSubscription()
	subscription.UserID = fixture.userID
	subscription.Endpoint = fixture.pushService.URL + "/" + strconv.Itoa(statusCode)
	subscription.P256DH = base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	subscription.Auth = base64.RawURLEncoding.EncodeToString(auth)
	subscription.Format = format
	require.NoError(t, fixture.session.Collection("PushSubscription").Save(&subscription, "seed"))

	return subscription.Endpoint
}

// args returns the task arguments that name the fixture's User and Notification
func (fixture *hndPushFixture) args() mapof.Any {
	return mapof.Any{"userId": fixture.userID.Hex(), "notificationId": fixture.notification.NotificationID.Hex()}
}

// requestCount returns how many requests the push service has received
func (fixture *hndPushFixture) requestCount() int {
	fixture.mutex.Lock()
	defer fixture.mutex.Unlock()
	return len(fixture.requests)
}

// endpoints returns the endpoint of every subscription still stored, sorted
func (fixture *hndPushFixture) endpoints(t *testing.T) []string {

	t.Helper()

	values, err := fixture.database.Collection("PushSubscription").Distinct(context.Background(), "endpoint", bson.M{})
	require.NoError(t, err)

	result := make([]string, 0, len(values))

	for _, value := range values {
		result = append(result, strings.TrimPrefix(value.(string), fixture.pushService.URL))
	}

	sort.Strings(result)
	return result
}

// TestSendWebPushNotification_BadArguments confirms that an unusable ID fails for good, before any lookup
func TestSendWebPushNotification_BadArguments(t *testing.T) {

	valid := primitive.NewObjectID().Hex()

	// check runs one task with a nil Factory and session, which proves that neither is reached
	check := func(name string, args mapof.Any, expectedMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := SendWebPushNotification(nil, nil, args)
			require.Equal(t, queue.ResultStatusFailure, result.Status)
			require.Equal(t, expectedMessage, derp.Message(result.Error))
		})
	}

	check("nil arguments", nil, "Invalid userId")
	check("no arguments", mapof.Any{}, "Invalid userId")
	check("an empty userId", mapof.Any{"userId": "", "notificationId": valid}, "Invalid userId")
	check("a userId that is too short", mapof.Any{"userId": "abc", "notificationId": valid}, "Invalid userId")
	check("a userId that is not hex", mapof.Any{"userId": "zzzzzzzzzzzzzzzzzzzzzzzz", "notificationId": valid}, "Invalid userId")
	check("a userId that is not UTF-8", mapof.Any{"userId": "\xff", "notificationId": valid}, "Invalid userId")
	check("a userId with a trailing space", mapof.Any{"userId": valid + " ", "notificationId": valid}, "Invalid userId")

	check("no notificationId", mapof.Any{"userId": valid}, "Invalid notificationId")
	check("an empty notificationId", mapof.Any{"userId": valid, "notificationId": ""}, "Invalid notificationId")
	check("a notificationId that is too long", mapof.Any{"userId": valid, "notificationId": valid + "00"}, "Invalid notificationId")
	check("a notificationId that is a number", mapof.Any{"userId": valid, "notificationId": 42}, "Invalid notificationId")
}

// TestSendWebPushNotification_NothingToPush confirms each way a task ends successfully without a push
func TestSendWebPushNotification_NothingToPush(t *testing.T) {

	t.Run("a Notification that was deleted", func(t *testing.T) {
		fixture := hndNewPushFixture(t)
		fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatWeb)

		args := mapof.Any{"userId": fixture.userID.Hex(), "notificationId": primitive.NewObjectID().Hex()}
		result := SendWebPushNotification(fixture.server.factory, fixture.session, args)

		require.Equal(t, queue.ResultStatusSuccess, result.Status)
		require.Zero(t, fixture.requestCount())
	})

	t.Run("a Notification that belongs to another User", func(t *testing.T) {
		fixture := hndNewPushFixture(t)
		fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatWeb)

		args := mapof.Any{"userId": primitive.NewObjectID().Hex(), "notificationId": fixture.notification.NotificationID.Hex()}
		result := SendWebPushNotification(fixture.server.factory, fixture.session, args)

		require.Equal(t, queue.ResultStatusSuccess, result.Status)
		require.Zero(t, fixture.requestCount())
	})

	t.Run("a Notification that was already read", func(t *testing.T) {
		fixture := hndNewPushFixture(t)
		fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatWeb)

		fixture.notification.ReadDate = 1700000000
		require.NoError(t, fixture.session.Collection("Notification").Save(&fixture.notification, "read"))

		result := SendWebPushNotification(fixture.server.factory, fixture.session, fixture.args())

		require.Equal(t, queue.ResultStatusSuccess, result.Status)
		require.Zero(t, fixture.requestCount())
	})

	t.Run("a Notification read at time zero counts as read", func(t *testing.T) {
		fixture := hndNewPushFixture(t)
		fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatWeb)

		fixture.notification.ReadDate = 0
		require.NoError(t, fixture.session.Collection("Notification").Save(&fixture.notification, "read"))

		result := SendWebPushNotification(fixture.server.factory, fixture.session, fixture.args())

		require.Equal(t, queue.ResultStatusSuccess, result.Status)
		require.Zero(t, fixture.requestCount())
	})

	t.Run("a User with no subscriptions", func(t *testing.T) {
		fixture := hndNewPushFixture(t)

		result := SendWebPushNotification(fixture.server.factory, fixture.session, fixture.args())

		require.Equal(t, queue.ResultStatusSuccess, result.Status)
		require.Zero(t, fixture.requestCount())
		require.Empty(t, fixture.reports.messages())
	})

	t.Run("another User's subscription is left alone", func(t *testing.T) {
		fixture := hndNewPushFixture(t)

		other := model.NewPushSubscription()
		other.UserID = primitive.NewObjectID()
		other.Endpoint = fixture.pushService.URL + "/201"
		require.NoError(t, fixture.session.Collection("PushSubscription").Save(&other, "seed"))

		result := SendWebPushNotification(fixture.server.factory, fixture.session, fixture.args())

		require.Equal(t, queue.ResultStatusSuccess, result.Status)
		require.Zero(t, fixture.requestCount())
	})
}

// TestSendWebPushNotification_DatabaseFailures confirms that a failed read is retried
func TestSendWebPushNotification_DatabaseFailures(t *testing.T) {

	t.Run("the Notification cannot be loaded", func(t *testing.T) {
		fixture := hndNewPushFixture(t)
		session := hndFailingSession{Session: fixture.session, failures: map[string]bool{"Notification.Load": true}}

		result := SendWebPushNotification(fixture.server.factory, session, fixture.args())

		require.Equal(t, queue.ResultStatusError, result.Status)
		require.Equal(t, "Loading Notification", derp.Message(result.Error))
		require.ErrorIs(t, result.Error, errHndForced)
	})

	t.Run("the subscriptions cannot be listed", func(t *testing.T) {
		fixture := hndNewPushFixture(t)
		fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatWeb)
		session := hndFailingSession{Session: fixture.session, failures: map[string]bool{"PushSubscription.Iterator": true}}

		result := SendWebPushNotification(fixture.server.factory, session, fixture.args())

		require.Equal(t, queue.ResultStatusError, result.Status)
		require.Equal(t, "Loading PushSubscriptions", derp.Message(result.Error))
		require.Zero(t, fixture.requestCount())
	})
}

// TestSendWebPushNotification_Delivers confirms that a browser and a mobile app are each sent
// their own encrypted message, and that the task succeeds
func TestSendWebPushNotification_Delivers(t *testing.T) {

	fixture := hndNewPushFixture(t)
	fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatWeb)
	fixture.subscribe(t, http.StatusOK, model.PushSubscriptionFormatMobile)

	result := SendWebPushNotification(fixture.server.factory, fixture.session, fixture.args())

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.NoError(t, result.Error)
	require.Empty(t, fixture.reports.messages())
	require.Equal(t, []string{"/200", "/201"}, fixture.endpoints(t), "a delivered subscription is kept")
	require.Equal(t, 2, fixture.requestCount())

	for index, request := range fixture.requests {
		require.Equal(t, http.MethodPost, request.Method)
		require.NotEmpty(t, fixture.bodies[index], "the message is encrypted, so only its presence is checked")

		// The browser's message is RFC 8291 "aes128gcm"; the mobile app's is Mastodon's older "aesgcm"
		switch request.URL.Path {
		case "/201":
			require.Equal(t, "aes128gcm", request.Header.Get("Content-Encoding"))
			require.NotContains(t, string(fixture.bodies[index]), "Bob liked your post")
		case "/200":
			require.Equal(t, "aesgcm", request.Header.Get("Content-Encoding"))
			require.NotContains(t, string(fixture.bodies[index]), "favourite")
		default:
			t.Fatalf("unexpected push to %s", request.URL.Path)
		}
	}
}

// TestSendWebPushNotification_PushServiceAnswers pins what each answer from a push service does to its subscription
func TestSendWebPushNotification_PushServiceAnswers(t *testing.T) {

	// check delivers to one subscription whose push service answers with statusCode
	check := func(name string, statusCode int, format string, expectKept bool, expectedReports []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			fixture := hndNewPushFixture(t)
			fixture.subscribe(t, statusCode, format)

			result := SendWebPushNotification(fixture.server.factory, fixture.session, fixture.args())

			require.Equal(t, queue.ResultStatusSuccess, result.Status, "one endpoint's answer never fails the task")
			require.Equal(t, 1, fixture.requestCount())
			require.Equal(t, expectedReports, fixture.reports.messages())

			if expectKept {
				require.Len(t, fixture.endpoints(t), 1)
				return
			}

			require.Empty(t, fixture.endpoints(t))
		})
	}

	none := []string{}
	refused := []string{"Web Push service refused delivery"}

	check("200 keeps the subscription", http.StatusOK, model.PushSubscriptionFormatWeb, true, none)
	check("201 keeps the subscription", http.StatusCreated, model.PushSubscriptionFormatWeb, true, none)
	check("299 keeps the subscription", 299, model.PushSubscriptionFormatWeb, true, none)
	check("404 prunes the subscription", http.StatusNotFound, model.PushSubscriptionFormatWeb, false, none)
	check("410 prunes the subscription", http.StatusGone, model.PushSubscriptionFormatWeb, false, none)
	check("410 prunes a mobile subscription", http.StatusGone, model.PushSubscriptionFormatMobile, false, none)
	check("300 is reported as a refusal", 300, model.PushSubscriptionFormatWeb, true, refused)
	check("400 is reported as a refusal", http.StatusBadRequest, model.PushSubscriptionFormatWeb, true, refused)
	check("403 is reported as a refusal", http.StatusForbidden, model.PushSubscriptionFormatWeb, true, refused)
	check("413 is reported as a refusal", http.StatusRequestEntityTooLarge, model.PushSubscriptionFormatMobile, true, refused)
	check("429 is reported as a refusal, and is not retried", http.StatusTooManyRequests, model.PushSubscriptionFormatWeb, true, refused)
	check("500 is reported as a refusal, and is not retried", http.StatusInternalServerError, model.PushSubscriptionFormatWeb, true, refused)
}

// TestSendWebPushNotification_OneFailureDoesNotStopTheOthers confirms that every subscription is
// tried, whatever happens to the ones before it
func TestSendWebPushNotification_OneFailureDoesNotStopTheOthers(t *testing.T) {

	fixture := hndNewPushFixture(t)

	// A subscription whose keys cannot be decoded fails before any request is made
	broken := model.NewPushSubscription()
	broken.UserID = fixture.userID
	broken.Endpoint = fixture.pushService.URL + "/broken"
	broken.P256DH = "not a key"
	broken.Auth = "not a secret"
	require.NoError(t, fixture.session.Collection("PushSubscription").Save(&broken, "seed"))

	brokenMobile := model.NewPushSubscription()
	brokenMobile.UserID = fixture.userID
	brokenMobile.Endpoint = fixture.pushService.URL + "/broken-mobile"
	brokenMobile.Format = model.PushSubscriptionFormatMobile
	require.NoError(t, fixture.session.Collection("PushSubscription").Save(&brokenMobile, "seed"))

	fixture.subscribe(t, http.StatusGone, model.PushSubscriptionFormatWeb)
	fixture.subscribe(t, http.StatusInternalServerError, model.PushSubscriptionFormatWeb)
	fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatMobile)

	result := SendWebPushNotification(fixture.server.factory, fixture.session, fixture.args())

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Equal(t, 3, fixture.requestCount(), "the two broken subscriptions make no request")
	require.Equal(t, []string{"/201", "/500", "/broken", "/broken-mobile"}, fixture.endpoints(t), "only the 410 is pruned")
	require.ElementsMatch(t, []string{"Sending push", "Sending push", "Web Push service refused delivery"}, fixture.reports.messages())
}

// TestSendPushToSubscription_PruneFails confirms that a failed prune is reported and nothing else happens
func TestSendPushToSubscription_PruneFails(t *testing.T) {

	fixture := hndNewPushFixture(t)
	endpoint := fixture.subscribe(t, http.StatusGone, model.PushSubscriptionFormatWeb)
	session := hndFailingSession{Session: fixture.session, failures: map[string]bool{"PushSubscription.HardDelete": true}}

	result := SendWebPushNotification(fixture.server.factory, session, fixture.args())

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Equal(t, []string{"Deleting expired PushSubscription"}, fixture.reports.messages())
	require.Equal(t, []string{strings.TrimPrefix(endpoint, fixture.pushService.URL)}, fixture.endpoints(t))
}

// TestSendPushToSubscription_NoVAPIDKeys confirms that a domain with no Domain record reports
// the failure and makes no request
func TestSendPushToSubscription_NoVAPIDKeys(t *testing.T) {

	fixture := hndNewPushFixture(t)
	fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatWeb)
	fixture.subscribe(t, http.StatusCreated, model.PushSubscriptionFormatMobile)
	session := hndFailingSession{Session: fixture.session, failures: map[string]bool{"Domain.Load": true}}

	result := SendWebPushNotification(fixture.server.factory, session, fixture.args())

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Zero(t, fixture.requestCount())
	require.Equal(t, []string{"Sending push", "Sending push"}, fixture.reports.messages())
	require.Equal(t, []string{"/201"}, fixture.endpoints(t), "both subscriptions share this endpoint, and both are kept")
}

// FuzzSendWebPushNotification_Arguments confirms that an unusable ID is a Failure and never a panic
func FuzzSendWebPushNotification_Arguments(f *testing.F) {

	f.Add("", "")
	f.Add("abc", "5f7c1e2a9b3d4c0012345678")
	f.Add("5f7c1e2a9b3d4c0012345678", "")
	f.Add("5f7c1e2a9b3d4c0012345678", "zzzzzzzzzzzzzzzzzzzzzzzz")
	f.Add("\xff", "\x00")

	f.Fuzz(func(t *testing.T, userID string, notificationID string) {

		_, userErr := primitive.ObjectIDFromHex(userID)
		_, notificationErr := primitive.ObjectIDFromHex(notificationID)

		// RULE: Two usable IDs reach the database, which this fuzz does not have
		if (userErr == nil) && (notificationErr == nil) {
			t.Skip()
		}

		result := SendWebPushNotification(nil, nil, mapof.Any{"userId": userID, "notificationId": notificationID})
		require.Equal(t, queue.ResultStatusFailure, result.Status)
		require.Error(t, result.Error)
	})
}
