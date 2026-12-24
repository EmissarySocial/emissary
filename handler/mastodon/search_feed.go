package mastodon

import (
	"context"
	"slices"
	"sync"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
)

// withoutBlockedAuthors removes each item whose author, at the same position in authors, is blocked
func withoutBlockedAuthors[T any](factory *service.Factory, session data.Session, auth model.Authorization, items []T, authors []model.PersonLink) ([]T, error) {

	// RULE: withoutBlocked edits the list it is given, so it gets a copy
	allowed, err := withoutBlocked(factory, session, auth, slices.Clone(authors))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.withoutBlockedAuthors", "Checking rules")
	}

	visible := make(map[string]bool, len(allowed))

	for _, author := range allowed {
		visible[author.ProfileURL] = true
	}

	result := make([]T, 0, len(items))

	for index := range items {
		if visible[authors[index].ProfileURL] {
			result = append(result, items[index])
		}
	}

	return result, nil
}

// buildStatuses builds each post in order, leaving out any that is not ready when the context ends
func buildStatuses(ctx context.Context, factory *service.Factory, found []foundStatus) []object.Status {

	statuses := make([]*object.Status, len(found))

	var waitGroup sync.WaitGroup

	// Each one is built alone, so that one slow server costs only its own post
	for index := range found {

		if found[index].build == nil {
			statuses[index] = &found[index].status
			continue
		}

		waitGroup.Add(1)

		go func() {
			defer recoverGoroutine("handler.mastodon.buildStatuses")
			defer waitGroup.Done()

			if status, ready := resolveWithin(ctx, factory, found[index].build); ready {
				statuses[index] = &status
			}
		}()
	}

	// Wait for them all, then keep the ones that were ready, in order
	waitGroup.Wait()

	result := make([]object.Status, 0, len(statuses))

	for _, status := range statuses {
		if status != nil {
			result = append(result, *status)
		}
	}

	// Some assembly required
	return result
}
