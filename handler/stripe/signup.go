package stripe

import (
	"io"
	"net/http"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/stripeapi"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/rs/zerolog/log"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/client"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// signupMaxBodyBytes caps the webhook body that PostSignupWebhook reads, matching handler/stripe.go
const signupMaxBodyBytes = 65535

// PostSignupWebhook receives and verifies a Stripe subscription webhook, then applies it to the signing-up User
func PostSignupWebhook(ctx *steranko.Context, factory *service.Factory, session data.Session, readOnlyDomain *model.Domain) error {

	const location = "handler.stripe.PostSignupWebhook"

	//////////////////////////////////////
	// 1. PREPARE AND VALIDATE THE REQUEST

	// RULE: Require that a registration form has been defined
	if !readOnlyDomain.HasRegistrationForm() {
		return derp.NotFound(location, "Stripe Webhook not defined (no registration form)")
	}

	// Collect Registration Metadata
	secret := readOnlyDomain.RegistrationData.GetString("stripe_webhook_secret")
	if secret == "" {
		return derp.Internal(location, "Stripe Webhook Secret not defined")
	}

	restrictedKey := readOnlyDomain.RegistrationData.GetString("stripe_restricted_key")
	if restrictedKey == "" {
		return derp.Internal(location, "Stripe Restricted Key not defined")
	}

	////////////////////////////////
	// 2. READ DATA FROM THE WEBHOOK

	// RULE: Read a bounded body, because this route is public and the signature is checked afterward
	payload, err := io.ReadAll(io.LimitReader(ctx.Request().Body, signupMaxBodyBytes))

	if err != nil {
		return derp.Wrap(err, location, "Reading request body")
	}

	// Verify the WebHook signature, whatever API version the endpoint uses
	signatureHeader := ctx.Request().Header.Get("Stripe-Signature")
	event, err := stripeapi.ConstructEvent(payload, signatureHeader, secret)

	if err != nil {
		return derp.Wrap(err, location, "Verifying webhook signature")
	}

	// Every other event is acknowledged and ignored
	if !isSubscriptionEvent(event.Type) {
		log.Trace().Str("event", string(event.Type)).Msg("Ignoring Stripe Webhook")
		return ctx.NoContent(http.StatusOK)
	}

	log.Trace().Str("event", string(event.Type)).Msg("Processing Stripe Webhook")

	////////////////////////////////
	// 3. APPLY THE EVENT TO THE USER

	// RULE: A failure is returned, not reported, so that Stripe gets an error and sends the event again
	if err := finishWebhook(factory, session, restrictedKey, event); err != nil {
		return derp.Wrap(err, location, "Applying subscription event", event.ID, string(event.Type))
	}

	return ctx.NoContent(http.StatusOK)
}

// isSubscriptionEvent returns TRUE if the event reports a change to a customer's subscription
func isSubscriptionEvent(eventType stripe.EventType) bool {
	return strings.HasPrefix(string(eventType), "customer.subscription.")
}

// finishWebhook applies a verified Stripe subscription event to the matching User record
func finishWebhook(factory *service.Factory, session data.Session, restrictedKey string, event stripe.Event) error {

	const location = "handler.stripe.finishWebhook"

	// Read only the subscription's ID from the event, which every API version shares
	eventObject, err := stripeapi.ParseEventObject(event)

	if err != nil {
		return derp.Wrap(err, location, "Reading subscription from event")
	}

	// RULE: Reload the subscription from Stripe, in the API version that stripe-go decodes
	subscription, err := loadStripeSubscription(restrictedKey, eventObject.ID)

	if err != nil {
		return derp.Wrap(err, location, "Loading subscription", eventObject.ID)
	}

	// This is the price that was paid, but it doesn't include the metadata we need,
	// so the product is loaded from the Stripe API below.
	price := getSubscriptionPrice(&subscription)

	if price == nil {
		return derp.BadRequest(location, "No price found in subscription", subscription.ID)
	}

	if err := loadStripeProduct(restrictedKey, price.Product); err != nil {
		return derp.Wrap(err, location, "Getting product details")
	}

	// Get ready to create/update a user
	userService := factory.User()
	user := model.NewUser()

	switch subscription.Status {

	// If the subscription is ACTIVE, then add the user and their group memberships
	case stripe.SubscriptionStatusActive,
		stripe.SubscriptionStatusTrialing:

		// Try to load/create the user
		if err := loadOrCreateUser(userService, session, restrictedKey, subscription.Customer, &user); err != nil {
			return derp.Wrap(err, location, "Creating customer", subscription.ID)
		}

		// Add the user to the designated groups
		if err := addGroups(factory.Group(), session, &user, price.Product, "add_groups"); err != nil {
			return derp.Wrap(err, location, "Adding groups", subscription.ID)
		}

		// Remove the user from the designated groups
		if err := removeGroups(factory.Group(), session, &user, price.Product, "remove_groups"); err != nil {
			return derp.Wrap(err, location, "Removing groups", subscription.ID)
		}

		// Set the user to "public" (if indicated by the Product metadata)
		setPublic(&user, price.Product, true)

	// Otherwise, CANCEL the user's subscription
	default:

		// If the user doesn't exist, then we don't have to cancel their access here.
		if err := loadUser(userService, session, subscription.Customer, &user); err != nil {

			if derp.IsNotFound(err) {
				return nil
			}

			return derp.Wrap(err, location, "Loading user to cancel", subscription.ID)
		}

		// Since this subscription is no longer active, remove the user from the designated groups
		if err := removeGroups(factory.Group(), session, &user, price.Product, "add_groups"); err != nil {
			return derp.Wrap(err, location, "Revoking groups", subscription.ID)
		}

		// Set the user to "private" (if indicated by the Product metadata)
		setPublic(&user, price.Product, false)
	}

	// Save the new User to the database.  Yay!
	if err := userService.Save(session, &user, "Created by Stripe Webhook"); err != nil {
		return derp.Wrap(err, location, "Saving user record")
	}

	// Success!
	return nil
}

// addGroups adds the User to each Group named in the Product's metadata under the provided key
func addGroups(groupService *service.Group, session data.Session, user *model.User, product *stripe.Product, key string) error {

	const location = "handler.stripe.addGroups"

	if user == nil {
		return nil
	}

	groupIDs, err := productGroupIDs(groupService, session, product, key)

	if err != nil {
		return derp.Wrap(err, location, "Loading groups", key)
	}

	for _, groupID := range groupIDs {
		user.AddGroup(groupID)
	}

	return nil
}

// removeGroups removes the User from each Group named in the Product's metadata under the provided key
func removeGroups(groupService *service.Group, session data.Session, user *model.User, product *stripe.Product, key string) error {

	const location = "handler.stripe.removeGroups"

	if user == nil {
		return nil
	}

	groupIDs, err := productGroupIDs(groupService, session, product, key)

	if err != nil {
		return derp.Wrap(err, location, "Loading groups", key)
	}

	for _, groupID := range groupIDs {
		user.RemoveGroup(groupID)
	}

	return nil
}

// productGroupIDs returns the IDs of the Groups whose tokens a Product's metadata lists under
// the provided key, skipping any token that names no Group
func productGroupIDs(groupService *service.Group, session data.Session, product *stripe.Product, key string) ([]primitive.ObjectID, error) {

	const location = "handler.stripe.productGroupIDs"

	if product == nil {
		return nil, nil
	}

	result := make([]primitive.ObjectID, 0)

	for token := range strings.SplitSeq(product.Metadata[key], ",") {

		// RULE: Skip an empty token, which a missing key or a stray comma leaves.
		// LoadByToken refuses one too, but would otherwise match every Group saved without a token.
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}

		// Locate the Group by its token or ID
		group := model.NewGroup()
		if err := groupService.LoadByToken(session, token, &group); err != nil {

			// A token that names no Group is a typo in the Stripe dashboard, and is skipped
			if derp.IsNotFound(err) {
				continue
			}

			// Any other error is returned, so that Stripe sends the event again
			return nil, derp.Wrap(err, location, "Loading group", token)
		}

		result = append(result, group.GroupID)
	}

	return result, nil
}

// setPublic sets the User's "IsPublic" flag to the specified value (if indicated by the Product metadata)
func setPublic(user *model.User, product *stripe.Product, value bool) {

	if user == nil {
		return
	}

	if product == nil {
		return
	}

	if setPublic := product.Metadata["set_public"]; setPublic == "true" {
		user.IsPublic = value
	}
}

// getSubscriptionPrice returns the Price of the first priced item in a Stripe subscription, or nil
func getSubscriptionPrice(subscription *stripe.Subscription) *stripe.Price {

	if items := subscription.Items; items != nil {
		for _, item := range items.Data {
			if item.Price != nil {
				return item.Price
			}
		}
	}

	return nil
}

// loadUser loads the User record that is mapped to the provided Stripe customer
func loadUser(userService *service.User, session data.Session, customer *stripe.Customer, user *model.User) error {

	if customer == nil {
		return derp.BadRequest("handler.stripe.loadUser", "Customer must not be nil")
	}

	// Try to load the user by their email address
	if err := userService.LoadByMapID(session, model.UserMapIDStripe, customer.ID, user); err != nil {
		return derp.Wrap(err, "handler.stripe.loadUser", "Loading user record")
	}

	return nil
}

// loadOrCreateUser loads the User mapped to a Stripe customer, creating one from the Stripe profile if none exists
func loadOrCreateUser(userService *service.User, session data.Session, apiKey string, customer *stripe.Customer, user *model.User) error {

	err := loadUser(userService, session, customer, user)

	if err == nil {
		return nil
	}

	if derp.IsNotFound(err) {

		if inner := loadStripeCustomer(apiKey, customer); inner != nil {
			return derp.Wrap(inner, "handler.stripe.loadOrCreateUser", "Loading customer from Stripe API")
		}

		if customer.Name != "" {
			user.DisplayName = customer.Name
		} else if customer.Description != "" {
			user.DisplayName = customer.Description
		}

		user.EmailAddress = customer.Email
		user.MapIDs[model.UserMapIDStripe] = customer.ID

		return nil
	}

	return derp.Wrap(err, "handler.stripe.loadOrCreateUser", "Loading user record")
}

// stripeBackends routes this package's Stripe API calls.  Nil uses Stripe's own API; only tests set it.
var stripeBackends *stripe.Backends

// newStripeClient returns a Stripe API client that uses the provided key
func newStripeClient(apiKey string) *client.API {

	stripeClient := client.API{}
	stripeClient.Init(apiKey, stripeBackends)

	return &stripeClient
}

// loadStripeSubscription loads a Stripe subscription from the Stripe API, using its ID
func loadStripeSubscription(apiKey string, subscriptionID string) (stripe.Subscription, error) {

	const location = "handler.stripe.loadStripeSubscription"

	if subscriptionID == "" {
		return stripe.Subscription{}, derp.BadRequest(location, "Subscription ID must not be empty")
	}

	// Load the Subscription
	params := stripe.SubscriptionParams{}
	value, err := newStripeClient(apiKey).Subscriptions.Get(subscriptionID, &params)

	if err != nil {
		return stripe.Subscription{}, derp.Wrap(err, location, "Loading subscription from Stripe API", subscriptionID)
	}

	if value == nil {
		return stripe.Subscription{}, derp.Internal(location, "Stripe API returned no subscription", subscriptionID)
	}

	// Fresh from the source
	return *value, nil
}

// loadStripeCustomer fills in a Stripe customer record from the Stripe API, using its ID
func loadStripeCustomer(apiKey string, customer *stripe.Customer) error {

	const location = "handler.stripe.loadStripeCustomer"

	if customer == nil {
		return derp.BadRequest(location, "Customer must not be nil")
	}

	if customer.ID == "" {
		return derp.BadRequest(location, "Customer.ID must not be empty")
	}

	// Load the Customer
	params := stripe.CustomerParams{}
	value, err := newStripeClient(apiKey).Customers.Get(customer.ID, &params)

	if err != nil {
		return derp.Wrap(err, location, "Loading customer from Stripe API")
	}

	// Copy the value from the API call into the original customer
	*customer = *value

	// Success
	return nil
}

// loadStripeProduct fills in a Stripe product record from the Stripe API, using its ID
func loadStripeProduct(apiKey string, product *stripe.Product) error {

	const location = "handler.stripe.loadStripeProduct"

	if product == nil {
		return derp.BadRequest(location, "Product must not be nil")
	}

	if product.ID == "" {
		return derp.BadRequest(location, "Product.ID must not be empty")
	}

	// Load the Product
	params := stripe.ProductParams{}
	value, err := newStripeClient(apiKey).Products.Get(product.ID, &params)

	if err != nil {
		return derp.Wrap(err, location, "Loading product from Stripe API")
	}

	// Copy the value from the API call into the original product
	*product = *value

	// Success
	return nil
}
