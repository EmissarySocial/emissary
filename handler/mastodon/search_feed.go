package mastodon

import (
	"context"
	"sync"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/toot/object"
)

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
