package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service/providers"
	"github.com/EmissarySocial/emissary/service/translator"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/maypok86/otter"
)

// translateCacheTTL is how long a translation is remembered before the vendor is asked again
const translateCacheTTL = 24 * time.Hour

// Translate machine-translates posts using this Domain's Translation connection
type Translate struct {
	connectionService *Connection                                                                     // loads this Domain's Translation connection
	newTranslator     func(connection model.Connection, apiKey string) (translator.Translator, error) // only tests replace it
	results           otter.Cache[string, translator.Result]                                          // translations, by a hash of what was asked
	languages         otter.Cache[string, translator.Languages]                                       // language lists, by vendor and server
	cached            bool                                                                            // FALSE if the caches could not be built
}

// NewTranslate returns a fully initialized Translate service
func NewTranslate(connectionService *Connection) Translate {

	const location = "service.NewTranslate"

	result := Translate{
		connectionService: connectionService,
		newTranslator:     newTranslator,
	}

	// Build both caches. Build fails only on invalid settings, and these are constant
	results, resultsErr := otter.MustBuilder[string, translator.Result](1000).WithTTL(translateCacheTTL).Build()
	languages, languagesErr := otter.MustBuilder[string, translator.Languages](16).WithTTL(translateCacheTTL).Build() // otter silently refuses every entry below a capacity of about 10

	if err := errors.Join(resultsErr, languagesErr); err != nil {
		derp.Report(derp.Wrap(err, location, "Creating memory caches"))
		return result
	}

	// Keep both caches
	result.results = results
	result.languages = languages
	result.cached = true

	// Ready to babble
	return result
}

// Close stops the caches' background cleanup
func (service *Translate) Close() {

	// RULE: A service without caches has nothing to stop
	if !service.cached {
		return
	}

	// Stop both caches
	service.results.Close()
	service.languages.Close()
}

/******************************************
 * Translation Methods
 ******************************************/

// IsEnabled returns TRUE if this Domain has an active Translation connection
func (service *Translate) IsEnabled(session data.Session) bool {
	_, _, err := service.getTranslator(session)
	return err == nil
}

// Translate translates HTML texts into the target language. An empty source asks the vendor to detect it.
// It returns a NotFound error when this Domain has no active Translation connection.
func (service *Translate) Translate(session data.Session, texts []string, source string, target string) (translator.Result, error) {

	const location = "service.Translate.Translate"

	// Find the vendor this Domain uses
	vendor, scope, err := service.getTranslator(session)

	if err != nil {
		return translator.Result{}, derp.Wrap(err, location, "Loading translator")
	}

	// Use a remembered translation, so the same post is only paid for once a day
	key := translateCacheKey(scope, source, target, texts)

	if service.cached {
		if result, exists := service.results.Get(key); exists {
			return result, nil
		}
	}

	// Ask the vendor
	result, err := vendor.Translate(texts, source, target)

	// RULE: A vendor's failure is a bad gateway, so its 404 is never mistaken for "translation is off"
	if err != nil {
		return translator.Result{}, derp.Wrap(err, location, "Translating texts", vendor.Name(), derp.WithBadGateway())
	}

	// Remember it for next time
	if service.cached {
		service.results.Set(key, result)
	}

	// Ciao for now
	return result, nil
}

// Languages lists every language this Domain's vendor can translate, and what each one can become.
// It returns a NotFound error when this Domain has no active Translation connection.
func (service *Translate) Languages(session data.Session) (translator.Languages, error) {

	const location = "service.Translate.Languages"

	// Find the vendor this Domain uses
	vendor, scope, err := service.getTranslator(session)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading translator")
	}

	// Use the remembered list, which rarely changes
	key := scope

	if service.cached {
		if result, exists := service.languages.Get(key); exists {
			return result, nil
		}
	}

	// Ask the vendor
	result, err := vendor.Languages()

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading languages", vendor.Name())
	}

	// Remember it for next time
	if service.cached {
		service.languages.Set(key, result)
	}

	// Polyglot mode: engaged
	return result, nil
}

/******************************************
 * Helper Methods
 ******************************************/

// getTranslator returns the vendor configured in this Domain's active Translation connection,
// plus a scope that names the vendor and server, for use in cache keys.
func (service *Translate) getTranslator(session data.Session) (translator.Translator, string, error) {

	const location = "service.Translate.getTranslator"

	// Load the active Translation connection
	connection := model.NewConnection()

	if err := service.connectionService.LoadActiveByType(session, model.ConnectionTypeTranslate, &connection); err != nil {

		// RULE: No connection means translation is turned off, which callers report as NotFound
		if derp.IsNotFound(err) {
			return nil, "", derp.NotFound(location, "Translation is not set up on this server")
		}

		return nil, "", derp.Wrap(err, location, "Loading Translation connection")
	}

	// Open the API key
	vault, err := service.connectionService.DecryptVault(&connection, "apiKey")

	if err != nil {
		return nil, "", derp.Wrap(err, location, "Decrypting API key")
	}

	// Build the vendor
	vendor, err := service.newTranslator(connection, vault.GetString("apiKey"))

	if err != nil {
		return nil, "", derp.Wrap(err, location, "Selecting vendor")
	}

	// Name the scope, so a new vendor or server never reuses an old answer
	scope := connection.Data.GetString("provider") + " " + connection.Data.GetString("serverURL")

	// Translator acquired
	return vendor, scope, nil
}

// newTranslator returns the vendor that a Translation connection selects
func newTranslator(connection model.Connection, apiKey string) (translator.Translator, error) {

	const location = "service.newTranslator"

	switch vendor := connection.Data.GetString("provider"); vendor {

	case providers.TranslateVendorDeepL:
		return translator.NewDeepL(apiKey), nil

	case providers.TranslateVendorLibreTranslate:
		return translator.NewLibreTranslate(connection.Data.GetString("serverURL"), apiKey), nil

	// RULE: An unknown vendor cannot translate anything
	default:
		return nil, derp.NotFound(location, "Translation connection names an unknown vendor", vendor)
	}
}

// translateCacheKey returns a hash that names one translation request
func translateCacheKey(scope string, source string, target string, texts []string) string {

	// Edited text, another language, or another vendor each give a different key.
	// A JSON array keeps the parts apart, so no two different requests can run together
	parts, _ := json.Marshal(append([]string{scope, source, target}, texts...)) // a slice of strings always marshals
	sum := sha256.Sum256(parts)
	return hex.EncodeToString(sum[:])
}
