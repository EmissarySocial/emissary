package service

import (
	"testing"

	"github.com/EmissarySocial/hannibal/clients"
	"github.com/stretchr/testify/require"
)

// These tests run hostile documents through the whole production stack, including ascache over a
// real replica set, because a poisoned entry only exists once the cache has written it.  They skip
// when no database is reachable, so `go test ./...` still passes on a machine without one.

// TestActivityStream_FullStack_ForeignDocumentCannotPlantAKey confirms that an actor served by one
// host, claiming another host's actor id, never becomes the key that signature verification reads.
func TestActivityStream_FullStack_ForeignDocumentCannotPlantAKey(t *testing.T) {

	// Cache poisoning: the planted key would verify activities that the attacker signs as the victim.
	database := newCycleTestDatabase(t)
	server := newCycleServer(t)

	// The victim lives at 127.0.0.1, which the cache treats as a different host from localhost
	victim := server.url("/actors/victim")
	server.serve("/actors/victim", keyedActor(victim, "PEM-GENUINE"))

	// The attacker, at localhost, serves a copy of the victim's actor carrying its own key
	server.serve("/actors/impostor", keyedActor(victim, "PEM-ATTACKER"))
	loadWithin(t, fullStack(server, clients.NewCarpool(), database), server.localhostURL("/actors/impostor"))

	// Loading the victim by its id, and its key by the keyId, must return the victim's own key
	actor := loadWithin(t, fullStack(server, clients.NewCarpool(), database), victim)
	require.Equal(t, "PEM-GENUINE", actor.PublicKey().PublicKeyPEM())

	key := loadWithin(t, fullStack(server, clients.NewCarpool(), database), victim+"#main-key")
	require.Equal(t, "PEM-GENUINE", key.PublicKeyPEM())
}

// TestActivityStream_FullStack_WrappedObjectCannotReplaceAPost confirms that a Create reached through
// an open redirect on the victim's host never becomes the cached copy of the victim's post.
func TestActivityStream_FullStack_WrappedObjectCannotReplaceAPost(t *testing.T) {

	// BUG-223: the fetch checked the Create's id and the cache checked the Note's, so both passed
	database := newCycleTestDatabase(t)
	server := newCycleServer(t)

	// The victim lives at 127.0.0.1, and has an open redirect as well as a post
	victim := server.url("/notes/victim")
	server.serve("/notes/victim", map[string]any{"id": victim, "type": "Note", "content": "GENUINE"})

	// The attacker, at localhost, serves a Create of its own that carries a copy of that post
	forgery := server.localhostURL("/activities/forgery")
	server.serve("/activities/forgery", map[string]any{
		"id":     forgery,
		"type":   "Create",
		"object": map[string]any{"id": victim, "type": "Note", "content": "FORGED"},
	})
	server.serveRedirect("/redirect", forgery)

	// The redirect returns the attacker's Create, which only names the victim's post
	wrapper := loadWithin(t, fullStack(server, clients.NewCarpool(), database), server.url("/redirect"))
	require.Equal(t, forgery, wrapper.ID())
	require.Equal(t, 1, server.requests("/activities/forgery"), "the redirect reached the attacker")

	// Loading the post by its id must return the victim's own text, from the victim's own server
	post := loadWithin(t, fullStack(server, clients.NewCarpool(), database), victim)
	require.Equal(t, "GENUINE", post.Content())
	require.Equal(t, 1, server.requests("/notes/victim"))
}

// keyedActor returns a minimal Person at the given id, publishing the given key at id#main-key
func keyedActor(id string, publicKeyPEM string) map[string]any {

	result := cycleActor(id)
	result["publicKey"] = map[string]any{
		"id":           id + "#main-key",
		"owner":        id,
		"publicKeyPem": publicKeyPEM,
	}

	return result
}
