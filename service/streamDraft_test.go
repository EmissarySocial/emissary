package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestMarkPromotionEdited pins which promotions date an edit: a changed text on a published Stream
func TestMarkPromotionEdited(t *testing.T) {

	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	published := func() model.Stream {
		stream := model.NewStream()
		stream.PublishDate = now.Add(-time.Hour).Unix()
		stream.IsOutbox.Set(true)
		stream.Label = "Title"
		stream.Summary = "Summary"
		stream.Content = model.Content{Raw: "first version"}
		return stream
	}

	tests := map[string]struct {
		edit     func(stream *model.Stream)
		expected int64
	}{
		"content changed":   {edit: func(stream *model.Stream) { stream.Content = model.Content{Raw: "second version"} }, expected: now.Unix()},
		"label changed":     {edit: func(stream *model.Stream) { stream.Label = "New title" }, expected: now.Unix()},
		"summary changed":   {edit: func(stream *model.Stream) { stream.Summary = "New summary" }, expected: now.Unix()},
		"nothing changed":   {edit: func(_ *model.Stream) {}, expected: 0},
		"only data changed": {edit: func(stream *model.Stream) { stream.Data = map[string]any{"stylesheet": "body{}"} }, expected: 0},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			previous := published()
			stream := previous
			test.edit(&stream)
			markPromotionEdited(&stream, &previous, now)
			require.Equal(t, test.expected, stream.EditDate)
		})
	}

	// Promoting a Stream that was never published is its first publication, not an edit
	t.Run("unpublished", func(t *testing.T) {
		previous := model.NewStream()
		stream := previous
		stream.Content = model.Content{Raw: "first version"}
		markPromotionEdited(&stream, &previous, now)
		require.Zero(t, stream.EditDate)
	})

	// A promotion that changes nothing keeps an earlier edit's date
	t.Run("keeps earlier edit", func(t *testing.T) {
		previous := published()
		previous.EditDate = now.Add(-time.Minute).Unix()
		stream := previous
		markPromotionEdited(&stream, &previous, now)
		require.Equal(t, previous.EditDate, stream.EditDate)
	})
}
