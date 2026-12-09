// Package translator turns the HTML of a post from one language into another.
//
// Emissary can use more than one machine-translation vendor, and each one gets a type here
// that wraps its HTTP API.  They all implement the Translator interface, so a Domain can be
// set up with whichever vendor its operator has an account for (or hosts themselves), and
// the calling code does not change.
//
// Texts go out and come back as HTML, so links, mentions, and paragraphs survive the trip.
// Language codes going in may be any ISO 639 tag ("en", "pt-BR"), and the codes coming back
// are always the lowercase two-letter base ("en", "pt"), which is what Mastodon clients expect.
//
// API keys travel in a request header or body, never in the URL, so they stay out of errors
// and logs.
package translator
