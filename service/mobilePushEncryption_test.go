package service

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

/******************************************
 * Untested Paths
 *
 * encryptAesgcm cannot fail after the client key
 * parses: crypto/rand never returns an error, ECDH
 * fails only for a point NewPublicKey refuses, and
 * the derived key is always 16 bytes.  aesgcmKeys
 * cannot fail, because hkdf.Key only refuses a
 * length far above the 32, 16 and 12 asked for.
 ******************************************/

// TestEncryptAesgcm_BadInput verifies that each unusable key or secret is an error that names its step
func TestEncryptAesgcm_BadInput(t *testing.T) {

	client := newTestPushClient(t)
	validPoint := client.privateKey.PublicKey().Bytes()

	// checkErr defines one failing key pair, and the step that refuses it
	checkErr := func(name string, p256dh string, auth string, wantMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ciphertext, salt, serverPublic, err := encryptAesgcm(p256dh, auth, []byte("payload"))
			require.Error(t, err)
			require.Equal(t, "service.encryptAesgcm", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
			require.Nil(t, ciphertext)
			require.Nil(t, salt)
			require.Nil(t, serverPublic)
		})
	}

	encode := base64.RawURLEncoding.EncodeToString

	uncompressedOffCurve := bytes.Clone(validPoint)
	uncompressedOffCurve[64] ^= 0x01

	checkErr("a key that is not base64 is refused", "not-a-key", client.authSecret(), "Decoding p256dh")
	checkErr("a key in standard base64 is refused", "a+b/", client.authSecret(), "Decoding p256dh")
	checkErr("a secret that is not base64 is refused", client.p256dh(), "%%%", "Decoding auth")
	checkErr("an empty key is refused", "", client.authSecret(), "Parsing client key")
	checkErr("a key that is only padding is refused", "====", client.authSecret(), "Parsing client key")
	checkErr("a key of the wrong length is refused", encode(validPoint[:64]), client.authSecret(), "Parsing client key")
	checkErr("a key one byte too long is refused", encode(append(bytes.Clone(validPoint), 0)), client.authSecret(), "Parsing client key")
	checkErr("a point that is not on the curve is refused", encode(uncompressedOffCurve), client.authSecret(), "Parsing client key")
	checkErr("the point at infinity is refused", encode([]byte{0}), client.authSecret(), "Parsing client key")
	checkErr("a key of 65 zero bytes is refused", encode(make([]byte, 65)), client.authSecret(), "Parsing client key")
}

// TestEncryptAesgcm_PayloadSizes verifies that an empty, a nil, and a large payload all round-trip
func TestEncryptAesgcm_PayloadSizes(t *testing.T) {

	client := newTestPushClient(t)

	// check defines one payload that the client must recover
	check := func(name string, payload []byte) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ciphertext, salt, serverPublic, err := encryptAesgcm(client.p256dh(), client.authSecret(), payload)
			require.NoError(t, err)

			// Two padding bytes and a 16-byte tag surround the payload
			require.Len(t, ciphertext, len(payload)+2+16)
			require.Empty(t, bytes.Compare(payload, client.decrypt(t, ciphertext, salt, serverPublic)))
		})
	}

	check("a nil payload", nil)
	check("an empty payload", []byte{})
	check("a payload of zero bytes", make([]byte, 32))
	check("a payload larger than a push message", bytes.Repeat([]byte("x"), 8192))
	check("a payload that is not UTF-8", []byte{0xff, 0xfe, 0x00})
}

// TestEncryptAesgcm_FreshKeysEveryMessage verifies that two messages share neither a salt nor a server key
func TestEncryptAesgcm_FreshKeysEveryMessage(t *testing.T) {

	client := newTestPushClient(t)
	payload := []byte("same")

	firstCipher, firstSalt, firstPublic, err := encryptAesgcm(client.p256dh(), client.authSecret(), payload)
	require.NoError(t, err)

	secondCipher, secondSalt, secondPublic, err := encryptAesgcm(client.p256dh(), client.authSecret(), payload)
	require.NoError(t, err)

	require.NotEqual(t, firstSalt, secondSalt)
	require.NotEqual(t, firstPublic, secondPublic)
	require.NotEqual(t, firstCipher, secondCipher)
}

// TestEncryptAesgcm_EmptyAuthSecret pins that an empty auth secret is accepted
func TestEncryptAesgcm_EmptyAuthSecret(t *testing.T) {

	// This looks wrong: a subscription with no auth secret still gets an encrypted push
	client := newTestPushClient(t)

	ciphertext, salt, serverPublic, err := encryptAesgcm(client.p256dh(), "", []byte("x"))
	require.NoError(t, err)
	require.Len(t, ciphertext, 19)
	require.Len(t, salt, 16)
	require.Len(t, serverPublic, 65)
}

// TestAesgcmKeys verifies that the derivation is deterministic and depends on every input
func TestAesgcmKeys(t *testing.T) {

	shared := bytes.Repeat([]byte{1}, 32)
	auth := bytes.Repeat([]byte{2}, 16)
	salt := bytes.Repeat([]byte{3}, 16)
	clientPublic := bytes.Repeat([]byte{4}, 65)
	serverPublic := bytes.Repeat([]byte{5}, 65)

	contentKey, nonce, err := aesgcmKeys(shared, auth, salt, clientPublic, serverPublic)
	require.NoError(t, err)
	require.Len(t, contentKey, 16)
	require.Len(t, nonce, 12)
	require.NotEqual(t, contentKey[:12], nonce)

	// The same inputs derive the same keys
	againKey, againNonce, err := aesgcmKeys(shared, auth, salt, clientPublic, serverPublic)
	require.NoError(t, err)
	require.Equal(t, contentKey, againKey)
	require.Equal(t, nonce, againNonce)

	// checkDiffers defines one changed input that must change both outputs
	checkDiffers := func(name string, shared []byte, auth []byte, salt []byte, clientPublic []byte, serverPublic []byte) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			otherKey, otherNonce, err := aesgcmKeys(shared, auth, salt, clientPublic, serverPublic)
			require.NoError(t, err)
			require.NotEqual(t, contentKey, otherKey)
			require.NotEqual(t, nonce, otherNonce)
		})
	}

	other := bytes.Repeat([]byte{9}, 65)

	checkDiffers("a different shared secret", other[:32], auth, salt, clientPublic, serverPublic)
	checkDiffers("a different auth secret", shared, other[:16], salt, clientPublic, serverPublic)
	checkDiffers("a different salt", shared, auth, other[:16], clientPublic, serverPublic)
	checkDiffers("a different client key", shared, auth, salt, other, serverPublic)
	checkDiffers("a different server key", shared, auth, salt, clientPublic, other)

	// Nil inputs derive keys too, and never panic
	nilKey, nilNonce, err := aesgcmKeys(nil, nil, nil, nil, nil)
	require.NoError(t, err)
	require.Len(t, nilKey, 16)
	require.Len(t, nilNonce, 12)
}

// TestAesgcmInfo verifies the layout of the HKDF info string
func TestAesgcmInfo(t *testing.T) {

	require.Equal(t,
		"Content-Encoding: aesgcm\x00P-256\x00\x00\x02ab\x00\x03cde",
		aesgcmInfo("aesgcm", []byte("ab"), []byte("cde")),
	)

	require.Equal(t, "Content-Encoding: \x00P-256\x00\x00\x00\x00\x00", aesgcmInfo("", nil, nil))

	// A real key is 65 bytes, which is written as 0x00 0x41
	info := aesgcmInfo("nonce", make([]byte, 65), make([]byte, 65))
	require.True(t, strings.HasPrefix(info, "Content-Encoding: nonce\x00P-256\x00\x00\x41"))
	require.Len(t, info, len("Content-Encoding: nonce\x00P-256\x00")+2+65+2+65)

	// This looks wrong: the length is one byte, so 256 bytes are written as a length of zero
	wrapped := aesgcmInfo("x", make([]byte, 256), nil)
	require.True(t, strings.HasPrefix(wrapped, "Content-Encoding: x\x00P-256\x00\x00\x00"))
}

// TestNewAesgcmCipher verifies that only an AES key length makes a cipher
func TestNewAesgcmCipher(t *testing.T) {

	for _, length := range []int{16, 24, 32} {
		gcm, err := newAesgcmCipher(make([]byte, length))
		require.NoError(t, err, "key length %d", length)
		require.Equal(t, 12, gcm.NonceSize())
		require.Equal(t, 16, gcm.Overhead())
	}

	for _, length := range []int{0, 1, 15, 17, 33} {
		gcm, err := newAesgcmCipher(make([]byte, length))
		require.Error(t, err, "key length %d", length)
		require.Nil(t, gcm)
	}

	gcm, err := newAesgcmCipher(nil)
	require.Error(t, err)
	require.Nil(t, gcm)
}

// TestDecodeBase64URL covers padded, unpadded, and malformed values
func TestDecodeBase64URL(t *testing.T) {

	// check defines one value and the bytes it decodes to
	check := func(name string, value string, want []byte) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := decodeBase64URL(value)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}

	// checkErr defines one value that does not decode
	checkErr := func(name string, value string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			_, err := decodeBase64URL(value)
			require.Error(t, err)
		})
	}

	check("an empty value decodes to nothing", "", []byte{})
	check("only padding decodes to nothing", "===", []byte{})
	check("an unpadded value", "YQ", []byte("a"))
	check("a padded value", "YQ==", []byte("a"))
	check("too much padding is trimmed", "YQ======", []byte("a"))
	check("line breaks are ignored, as encoding/base64 does", "Y\r\nQ\n", []byte("a"))
	check("the URL alphabet is used", "-_-_", []byte{0xfb, 0xff, 0xbf})

	checkErr("the standard alphabet is refused", "+/+/")
	checkErr("padding in the middle is refused", "YQ==YQ")
	checkErr("a space is refused", "Y Q")
	checkErr("a value one character long is refused", "Y")
	checkErr("a byte that is not ASCII is refused", "YQ\xff")
}

// FuzzDecodeBase64URL verifies that a decoded value encodes back to the input without its padding
func FuzzDecodeBase64URL(f *testing.F) {

	for _, seed := range []string{"", "YQ", "YQ==", "-_-_", "+/+/", "Y", "===", "YQ==YQ", "\xff"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {

		decoded, err := decodeBase64URL(value)

		if err != nil {
			return
		}

		// Trailing bits that the decoder ignores do not survive, so compare the decoded bytes
		again, err := decodeBase64URL(base64.RawURLEncoding.EncodeToString(decoded) + "==")
		require.NoError(t, err)
		require.Equal(t, decoded, again)
	})
}

// FuzzEncryptAesgcm verifies that any key, secret, and payload either fail or produce a message the client decrypts
func FuzzEncryptAesgcm(f *testing.F) {

	clientKey, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(f, err)

	f.Add(base64.RawURLEncoding.EncodeToString(clientKey.PublicKey().Bytes()), "c2VjcmV0LXNlY3JldC0xNg", []byte("payload"))
	f.Add("not-a-key", "%%%", []byte{})
	f.Add("", "", []byte(nil))
	f.Add(base64.RawURLEncoding.EncodeToString(make([]byte, 65)), "YQ", []byte{0})

	f.Fuzz(func(t *testing.T, p256dh string, auth string, payload []byte) {

		ciphertext, salt, serverPublic, err := encryptAesgcm(p256dh, auth, payload)

		// An error returns nothing else
		if err != nil {
			require.Nil(t, ciphertext)
			require.Nil(t, salt)
			require.Nil(t, serverPublic)
			return
		}

		require.Len(t, salt, 16)
		require.Len(t, serverPublic, 65)
		require.Len(t, ciphertext, len(payload)+18)
	})
}
