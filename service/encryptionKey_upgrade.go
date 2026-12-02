package service

import (
	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
)

/******************************************
 * Upgrading Stored Keys
 *
 * The EncryptionKey-Upgrade task brings the keys written by an
 * older server up to date: one live key for each actor and
 * algorithm, each with its private half sealed in its Vault.
 ******************************************/

// EncryptionKeyUpgradeTaskName names the queue task that leaves each actor one EncryptionKey for
// each algorithm, and seals every private key that is still stored in plaintext
const EncryptionKeyUpgradeTaskName = "EncryptionKey-Upgrade"

// EncryptionKeyUpgradeDatabaseVersion is the database version that names the algorithm of every
// stored key.  The upgrade task waits for it, because a key with no algorithm is not sealed.
const EncryptionKeyUpgradeDatabaseVersion uint = 42

// RemoveDuplicates leaves each actor one live EncryptionKey for each algorithm, the oldest, and
// builds the unique index that keeps it so.  It needs a session with no transaction.
func (service *EncryptionKey) RemoveDuplicates(session data.Session) (int, error) {

	const location = "service.EncryptionKey.RemoveDuplicates"

	count, err := queries.DeduplicateEncryptionKeys(session.Context(), service.collection(session))

	if err != nil {
		return count, derp.Wrap(err, location, "Removing duplicate EncryptionKeys")
	}

	return count, nil
}

// SealPrivateKeys moves every private key that is still stored in plaintext into its Vault.  It
// returns the number of keys sealed.  A key that cannot be sealed is reported, and stays as it was.
func (service *EncryptionKey) SealPrivateKeys(session data.Session) (int, error) {

	const location = "service.EncryptionKey.SealPrivateKeys"

	// RULE: No usable master key means nothing is sealed.  There is no plaintext fallback to write.
	if _, err := config.DecodeMasterKey(service.masterKey); err != nil {
		return 0, derp.Wrap(err, location, "Reading master key")
	}

	// RULE: Only a key that names its algorithm.  The database upgrade names the rest, and a save
	// of a copy loaded before that would write the empty algorithm back over it.
	criteria := exp.NotEqual("encoding", model.EncryptionKeyEncodingVault).
		And(exp.Equal("algorithm", model.EncryptionKeyAlgorithmRSA).OrEqual("algorithm", model.EncryptionKeyAlgorithmEd25519))

	iterator, err := service.List(session, criteria)

	if err != nil {
		return 0, derp.Wrap(err, location, "Loading EncryptionKeys that are not sealed")
	}

	defer derp.ReportFunc(iterator.Close)

	count := 0

	for encryptionKey := model.NewEncryptionKey(); iterator.Next(&encryptionKey); encryptionKey = model.NewEncryptionKey() {

		// RULE: A run that is out of time stops, and says so, so that the task is run again
		if err := session.Context().Err(); err != nil {
			return count, derp.Wrap(err, location, "Stopping before every key was sealed")
		}

		if err := service.sealStored(session, &encryptionKey); err != nil {
			derp.Report(derp.Wrap(err, location, "Sealing private key", encryptionKey.EncryptionKeyID))
			continue
		}

		count++
	}

	// A cursor that failed ends the loop just as an empty one does
	if err := iterator.Error(); err != nil {
		return count, derp.Wrap(err, location, "Reading EncryptionKeys that are not sealed")
	}

	return count, nil
}

// sealStored moves the plaintext private key of a stored EncryptionKey into its Vault, and saves it
func (service *EncryptionKey) sealStored(session data.Session, encryptionKey *model.EncryptionKey) error {

	const location = "service.EncryptionKey.sealStored"

	privatePEM := encryptionKey.PrivatePEM

	if privatePEM == "" {
		return derp.Internal(location, "EncryptionKey has no private key to seal", encryptionKey.EncryptionKeyID)
	}

	// RULE: Never save a key that names no algorithm, because no lookup would find it again
	if encryptionKey.Algorithm == "" {
		return derp.Internal(location, "EncryptionKey names no algorithm", encryptionKey.EncryptionKeyID)
	}

	if err := service.seal(encryptionKey, privatePEM); err != nil {
		return derp.Wrap(err, location, "Sealing private key", encryptionKey.EncryptionKeyID)
	}

	// RULE: The plaintext copy is discarded only once the sealed copy is known to open to the same key
	opened, err := service.privatePEM(encryptionKey)

	if err != nil {
		return derp.Wrap(err, location, "Opening the sealed private key", encryptionKey.EncryptionKeyID)
	}

	if opened != privatePEM {
		return derp.Internal(location, "Sealed private key does not match the original", encryptionKey.EncryptionKeyID)
	}

	if err := service.Save(session, encryptionKey, "Private key sealed"); err != nil {
		return derp.Wrap(err, location, "Saving EncryptionKey", encryptionKey.EncryptionKeyID)
	}

	return nil
}
