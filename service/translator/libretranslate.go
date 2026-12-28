package translator

import (
	"strings"

	"github.com/benpate/derp"
	"github.com/benpate/remote"
)

// LibreTranslate translates texts using a LibreTranslate server, which may be self-hosted
type LibreTranslate struct {
	serverURL string // the server's address, with no trailing slash
	apiKey    string // sent in the request body; empty for servers that do not ask for one
}

// libreDetectedLanguage is the language LibreTranslate found in the source text
type libreDetectedLanguage struct {
	Language string `json:"language"`
}

// libreTranslateResponse is the body LibreTranslate sends back from /translate when sent a list of texts
type libreTranslateResponse struct {
	TranslatedText   []string                `json:"translatedText"`
	DetectedLanguage []libreDetectedLanguage `json:"detectedLanguage"`
}

// libreLanguage is one language in a LibreTranslate /languages response
type libreLanguage struct {
	Code    string   `json:"code"`
	Targets []string `json:"targets"`
}

// NewLibreTranslate returns a LibreTranslate translator for the server at serverURL.
// The apiKey may be empty for servers that do not require one.
func NewLibreTranslate(serverURL string, apiKey string) LibreTranslate {

	return LibreTranslate{
		serverURL: strings.TrimRight(serverURL, "/"),
		apiKey:    apiKey,
	}
}

// Name returns the vendor's name. Implements the Translator interface.
func (libre LibreTranslate) Name() string {
	return "LibreTranslate"
}

// Translate translates HTML texts into the target language. Implements the Translator interface.
func (libre LibreTranslate) Translate(texts []string, source string, target string) (Result, error) {

	const location = "service.translator.LibreTranslate.Translate"

	// RULE: Nothing to translate means nothing to send
	if len(texts) == 0 {
		return Result{}, nil
	}

	// Let the server detect the source language when none is given
	if source = baseLanguage(source); source == "" {
		source = "auto"
	}

	// Build the request. The key goes in the body, which keeps it out of URLs and logs
	body := map[string]any{
		"q":      texts,
		"source": source,
		"target": baseLanguage(target),
		"format": "html",
	}

	if libre.apiKey != "" {
		body["api_key"] = libre.apiKey
	}

	// Send the texts to the server
	response := libreTranslateResponse{}

	txn := remote.Post(libre.serverURL + "/translate").
		AllowPrivateIPs(true). // the server is often on the same machine or network
		JSON(body).
		Result(&response)

	if err := txn.Send(); err != nil {
		return Result{}, derp.Wrap(err, location, "Calling LibreTranslate")
	}

	// RULE: LibreTranslate must send back one translation for each text, or they cannot be matched up
	if len(response.TranslatedText) != len(texts) {
		return Result{}, derp.Internal(location, "LibreTranslate returned the wrong number of translations", len(texts), len(response.TranslatedText))
	}

	// Report the language it detected, else the one we told it
	result := Result{
		Texts:    response.TranslatedText,
		Provider: libre.Name(),
	}

	if source != "auto" {
		result.DetectedLanguage = source
	}

	if len(response.DetectedLanguage) > 0 {
		result.DetectedLanguage = baseLanguage(response.DetectedLanguage[0].Language)
	}

	// ¡Hasta la vista, baby!
	return result, nil
}

// Languages lists the languages this server can translate. Implements the Translator interface.
func (libre LibreTranslate) Languages() (Languages, error) {

	const location = "service.translator.LibreTranslate.Languages"

	// Ask the server for its list
	response := make([]libreLanguage, 0)

	txn := remote.Get(libre.serverURL + "/languages").
		AllowPrivateIPs(true).
		Result(&response)

	if err := txn.Send(); err != nil {
		return nil, derp.Wrap(err, location, "Calling LibreTranslate")
	}

	// Each language already names its own targets, so just pair them up
	result := make(Languages, len(response))

	for _, language := range response {
		source := baseLanguage(language.Code)
		result[source] = newLanguages([]string{source}, language.Targets)[source]
	}

	// Babel fish, deployed
	return result, nil
}
