package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service/providers"
	"github.com/EmissarySocial/emissary/service/translator"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// fakeTranslator answers every request by tagging each text, and counts the calls it receives
type fakeTranslator struct {
	calls *int  // how many times the vendor was asked for anything
	fail  error // returned by every call, when set
}

// Name returns the fake vendor's name
func (fake fakeTranslator) Name() string {
	return "Fake"
}

// Translate tags each text with the target language
func (fake fakeTranslator) Translate(texts []string, source string, target string) (translator.Result, error) {

	// Count the call, even one that fails
	*fake.calls++

	// Fail when the test asked for it
	if fake.fail != nil {
		return translator.Result{}, fake.fail
	}

	// Tag each text with its target
	result := translator.Result{DetectedLanguage: "de", Provider: fake.Name()}

	for _, text := range texts {
		result.Texts = append(result.Texts, "["+target+"] "+text)
	}

	// Sehr gut
	return result, nil
}

// Languages returns a fixed pair of languages
func (fake fakeTranslator) Languages() (translator.Languages, error) {

	// Count the call, even one that fails
	*fake.calls++

	// Fail when the test asked for it
	if fake.fail != nil {
		return nil, fake.fail
	}

	// Two languages walk into a bar...
	return translator.Languages{"de": {"en"}, "en": {"de"}}, nil
}

// newTestTranslate returns a Translate service whose Domain holds one Translation connection, a session
// that reaches it, the connection as the fake vendor received it, and the vendor's call counter.
func newTestTranslate(t *testing.T, active bool, vendor string, fail error) (*Translate, data.Session, *model.Connection, *int) {

	t.Helper()

	// Store a Domain that holds the Translation connection
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	connection := model.NewConnection()
	connection.ProviderID = model.ConnectionProviderTranslate
	connection.Type = model.ConnectionTypeTranslate
	connection.Active = active
	connection.Data["provider"] = vendor
	connection.Data["serverURL"] = "https://translate.example.com"
	connection.Vault = newSealedVault(t, "apiKey", "secret-key")

	domainService := NewDomain()
	writableDomain := model.NewWritableDomain()
	writableDomain.Hostname = "example.com"
	writableDomain.Connections[connection.ProviderID] = connection
	require.NoError(t, domainService.Save(session, &writableDomain, "Created"))

	// Load connections from that Domain, sealed with the test key
	connectionService := Connection{
		domainService:   &domainService,
		providerService: &Provider{},
		masterKey:       testDomainCipher,
		host:            "https://example.com",
	}

	// Swap the real vendor for the fake, recording what it was built from
	calls := 0
	received := model.NewConnection()
	service := NewTranslate(&connectionService)
	t.Cleanup(service.Close)

	realTranslator := service.newTranslator
	service.newTranslator = func(connection model.Connection, apiKey string) (translator.Translator, error) {

		// RULE: The fake stands in only for vendors the real switch accepts
		if _, err := realTranslator(connection, apiKey); err != nil {
			return nil, err
		}

		// Record what the vendor was built from, then hand back the fake
		received = connection
		received.Data["apiKey"] = apiKey
		return fakeTranslator{calls: &calls, fail: fail}, nil
	}

	// Ready for testing
	return &service, session, &received, &calls
}

// TestTranslate_Translate confirms a translation comes back from the vendor, built from the decrypted key
func TestTranslate_Translate(t *testing.T) {

	service, session, received, calls := newTestTranslate(t, true, providers.TranslateVendorDeepL, nil)

	result, err := service.Translate(session, []string{"<p>Hallo</p>"}, "", "en")
	require.NoError(t, err)
	require.Equal(t, []string{"[en] <p>Hallo</p>"}, result.Texts)
	require.Equal(t, "Fake", result.Provider)
	require.Equal(t, 1, *calls)
	require.Equal(t, "secret-key", received.Data.GetString("apiKey"))
}

// TestTranslate_Translate_Cached confirms the same request is answered from memory, and a different one is not
func TestTranslate_Translate_Cached(t *testing.T) {

	service, session, _, calls := newTestTranslate(t, true, providers.TranslateVendorLibreTranslate, nil)

	// Ask twice for the same thing, which only reaches the vendor once
	for range 2 {
		_, err := service.Translate(session, []string{"Hallo"}, "", "en")
		require.NoError(t, err)
	}

	require.Equal(t, 1, *calls)

	// Another target, another source, or edited text each reach the vendor again
	_, err := service.Translate(session, []string{"Hallo"}, "", "fr")
	require.NoError(t, err)
	_, err = service.Translate(session, []string{"Hallo"}, "de", "en")
	require.NoError(t, err)
	_, err = service.Translate(session, []string{"Hallo!"}, "", "en")
	require.NoError(t, err)

	require.Equal(t, 4, *calls)
}

// TestTranslate_Translate_FailureNotCached confirms a failed request is passed along and tried again next time
func TestTranslate_Translate_FailureNotCached(t *testing.T) {

	service, session, _, calls := newTestTranslate(t, true, providers.TranslateVendorDeepL, derp.Internal("test", "quota used up"))

	for range 2 {
		_, err := service.Translate(session, []string{"Hallo"}, "", "en")
		require.Error(t, err)
	}

	require.Equal(t, 2, *calls)
}

// TestTranslate_VendorNotFound confirms a vendor's 404 comes back as a bad gateway, not as translation turned off
func TestTranslate_VendorNotFound(t *testing.T) {

	service, session, _, _ := newTestTranslate(t, true, providers.TranslateVendorDeepL, derp.NotFound("test", "model not found"))

	_, err := service.Translate(session, []string{"Hallo"}, "", "en")
	require.False(t, derp.IsNotFound(err))
	require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err))
}

// TestTranslate_Disabled confirms that an inactive connection turns translation off, as a NotFound error
func TestTranslate_Disabled(t *testing.T) {

	service, session, _, calls := newTestTranslate(t, false, providers.TranslateVendorDeepL, nil)

	require.False(t, service.IsEnabled(session))

	_, err := service.Translate(session, []string{"Hallo"}, "", "en")
	require.True(t, derp.IsNotFound(err))

	_, err = service.Languages(session)
	require.True(t, derp.IsNotFound(err))

	require.Zero(t, *calls)
}

// TestTranslate_UnknownVendor confirms that a connection naming no known vendor turns translation off
func TestTranslate_UnknownVendor(t *testing.T) {

	service, session, _, calls := newTestTranslate(t, true, "GOOGLE", nil)

	require.False(t, service.IsEnabled(session))

	_, err := service.Translate(session, []string{"Hallo"}, "", "en")
	require.True(t, derp.IsNotFound(err))
	require.Zero(t, *calls)
}

// TestTranslate_Enabled confirms that an active connection with a known vendor turns translation on
func TestTranslate_Enabled(t *testing.T) {

	service, session, _, _ := newTestTranslate(t, true, providers.TranslateVendorLibreTranslate, nil)
	require.True(t, service.IsEnabled(session))
}

// TestTranslate_Languages confirms the language list comes from the vendor, and is remembered
func TestTranslate_Languages(t *testing.T) {

	service, session, _, calls := newTestTranslate(t, true, providers.TranslateVendorDeepL, nil)

	for range 2 {
		languages, err := service.Languages(session)
		require.NoError(t, err)
		require.Equal(t, translator.Languages{"de": {"en"}, "en": {"de"}}, languages)
	}

	require.Equal(t, 1, *calls)
}

// TestNewTranslator confirms each vendor value builds its own translator
func TestNewTranslator(t *testing.T) {

	connection := model.NewConnection()

	connection.Data["provider"] = providers.TranslateVendorDeepL
	vendor, err := newTranslator(connection, "key")
	require.NoError(t, err)
	require.IsType(t, translator.DeepL{}, vendor)

	connection.Data["provider"] = providers.TranslateVendorLibreTranslate
	vendor, err = newTranslator(connection, "")
	require.NoError(t, err)
	require.IsType(t, translator.LibreTranslate{}, vendor)
}

// TestTranslateCacheKey confirms that parts cannot run together into the same key
func TestTranslateCacheKey(t *testing.T) {
	require.NotEqual(t, translateCacheKey("A", "", "en", []string{"b", "c"}), translateCacheKey("A", "", "en", []string{"bc"}))
	require.NotEqual(t, translateCacheKey("A", "", "en", []string{"b"}), translateCacheKey("A", "", "fr", []string{"b"}))
	require.Equal(t, translateCacheKey("A", "", "en", []string{"b"}), translateCacheKey("A", "", "en", []string{"b"}))
}

// TestTranslate_ZeroClose confirms a service without caches can be closed, as a zero Factory does
func TestTranslate_ZeroClose(t *testing.T) {
	service := Translate{}
	service.Close()
}
