package ascache

import "github.com/benpate/derp"

// Revalidate reloads a document from the source even if it has not yet expired.
// This potentially updates the cache timeout value, keeping the document
// "fresh" in the cache for longer.
func (client *Client) Revalidate(url string, options ...any) error {

	const location = "tools.ascache.Client.Revalidate"

	// RULE: Revalidating means fetching again, which needs an inner client
	if client.innerClient == nil {
		return derp.Internal(location, "Cache has no inner client to fetch from", url)
	}

	// Retrieve the requested document from the inner client
	result, err := client.innerClient.Load(url, options...)

	if err != nil {
		return derp.Wrap(err, location, "Loading document from inner client", url)
	}

	// Connect to the database
	ctx, cancel := timeoutContext(directWriteTimeout)
	defer cancel()

	// Save the updated document to the database
	value := asValue(result)
	if err := client.save(ctx, url, &value); err != nil {
		return derp.Wrap(err, location, "Saving revalidated document", url)
	}

	return nil
}
