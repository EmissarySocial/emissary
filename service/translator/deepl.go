package translator

import (
	"strings"

	"github.com/benpate/derp"
	"github.com/benpate/remote"
)

// deeplProURL is the API host for paid DeepL accounts
const deeplProURL = "https://api.deepl.com"

// deeplFreeURL is the API host for free DeepL accounts
const deeplFreeURL = "https://api-free.deepl.com"

// DeepL translates texts using the DeepL API
type DeepL struct {
	apiKey          string // sent in the Authorization header, never in the URL
	baseURL         string // the free or paid API host; only tests point it elsewhere
	allowPrivateIPs bool   // lets a test reach a loopback server; never set in production
}

// deeplTranslation is one translated text in a DeepL response
type deeplTranslation struct {
	DetectedSourceLanguage string `json:"detected_source_language"`
	Text                   string `json:"text"`
}

// deeplTranslateResponse is the body DeepL sends back from /v2/translate
type deeplTranslateResponse struct {
	Translations []deeplTranslation `json:"translations"`
}

// deeplLanguage is one language in a DeepL /v2/languages response
type deeplLanguage struct {
	Language string `json:"language"`
}

// NewDeepL returns a DeepL translator, using the free or paid host to match the API key
func NewDeepL(apiKey string) DeepL {

	// Free-plan keys end in ":fx" and only work on the free host
	baseURL := deeplProURL

	if strings.HasSuffix(apiKey, ":fx") {
		baseURL = deeplFreeURL
	}

	return DeepL{
		apiKey:  apiKey,
		baseURL: baseURL,
	}
}

// Name returns the vendor's name. Implements the Translator interface.
func (deepl DeepL) Name() string {
	return "DeepL.com"
}

// Translate translates HTML texts into the target language. Implements the Translator interface.
func (deepl DeepL) Translate(texts []string, source string, target string) (Result, error) {

	const location = "service.translator.DeepL.Translate"

	// RULE: Nothing to translate means nothing to pay for
	if len(texts) == 0 {
		return Result{}, nil
	}

	// Build the request. An empty source_lang is left out, so DeepL detects it
	body := map[string]any{
		"text":         texts,
		"target_lang":  deeplTarget(target),
		"tag_handling": "html",
	}

	if source = baseLanguage(source); source != "" {
		body["source_lang"] = strings.ToUpper(source)
	}

	// Send the texts to DeepL
	response := deeplTranslateResponse{}

	txn := remote.Post(deepl.baseURL+"/v2/translate").
		Header("Authorization", "DeepL-Auth-Key "+deepl.apiKey).
		AllowPrivateIPs(deepl.allowPrivateIPs).
		JSON(body).
		Result(&response)

	if err := txn.Send(); err != nil {
		return Result{}, derp.Wrap(err, location, "Calling DeepL")
	}

	// RULE: DeepL must send back one translation for each text, or they cannot be matched up
	if len(response.Translations) != len(texts) {
		return Result{}, derp.Internal(location, "DeepL returned the wrong number of translations", len(texts), len(response.Translations))
	}

	// Collect the translations in the order they were sent
	result := Result{
		Texts:            make([]string, len(texts)),
		DetectedLanguage: baseLanguage(response.Translations[0].DetectedSourceLanguage),
		Provider:         deepl.Name(),
	}

	for index, translation := range response.Translations {
		result.Texts[index] = translation.Text
	}

	// Danke schön
	return result, nil
}

// Languages lists the languages DeepL can translate. Implements the Translator interface.
func (deepl DeepL) Languages() (Languages, error) {

	const location = "service.translator.DeepL.Languages"

	// Load the source list. DeepL keeps it apart from the target list
	sources, err := deepl.languageCodes("source")

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading source languages")
	}

	// Load the target list
	targets, err := deepl.languageCodes("target")

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading target languages")
	}

	return newLanguages(sources, targets), nil
}

// languageCodes returns DeepL's language codes of one type ("source" or "target")
func (deepl DeepL) languageCodes(languageType string) ([]string, error) {

	const location = "service.translator.DeepL.languageCodes"

	// Ask DeepL for its list
	response := make([]deeplLanguage, 0)

	txn := remote.Get(deepl.baseURL+"/v2/languages").
		Query("type", languageType).
		Header("Authorization", "DeepL-Auth-Key "+deepl.apiKey).
		AllowPrivateIPs(deepl.allowPrivateIPs).
		Result(&response)

	if err := txn.Send(); err != nil {
		return nil, derp.Wrap(err, location, "Calling DeepL")
	}

	// Keep just the codes
	result := make([]string, len(response))

	for index, language := range response {
		result[index] = language.Language
	}

	// Lost in translation? Not today.
	return result, nil
}

// deeplTarget returns DeepL's code for a target language
func deeplTarget(target string) string {

	// DeepL wants a regional English and Portuguese, so the bare codes get a default region
	switch base := baseLanguage(target); base {

	case "en":
		return "EN-US"

	case "pt":
		return "PT-BR"

	default:
		return strings.ToUpper(base)
	}
}
