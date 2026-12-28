package mastodon

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStoreMedia writes no file for an invalid record, and removes the file when the record fails to save
func TestStoreMedia(t *testing.T) {

	run := func(validateErr error, putErr error, saveErr error) ([]string, error) {
		steps := []string{}
		step := func(name string, err error) func() error {
			return func() error { steps = append(steps, name); return err }
		}
		err := storeMedia(step("validate", validateErr), step("put", putErr), step("save", saveErr), step("remove", nil))
		return steps, err
	}

	t.Run("Success", func(t *testing.T) {
		steps, err := run(nil, nil, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"validate", "put", "save"}, steps)
	})

	t.Run("InvalidRecord", func(t *testing.T) {
		steps, err := run(errors.New("invalid"), nil, nil)
		require.Error(t, err)
		require.Equal(t, []string{"validate"}, steps, "no file is written")
	})

	t.Run("FileFails", func(t *testing.T) {
		steps, err := run(nil, errors.New("disk full"), nil)
		require.Error(t, err)
		require.Equal(t, []string{"validate", "put"}, steps)
	})

	t.Run("RecordFails", func(t *testing.T) {
		steps, err := run(nil, nil, errors.New("database down"))
		require.Error(t, err)
		require.Equal(t, []string{"validate", "put", "save", "remove"}, steps, "the orphaned file is removed")
	})
}
