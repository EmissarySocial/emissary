package nodeinfo

import (
	"context"
	"slices"
	"strings"

	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/rosetta/compare"
	"github.com/benpate/rosetta/slice"
)

// Client fetches NodeInfo documents from remote Fediverse servers
type Client struct {
	options []remote.Option
}

// NewClient returns a fully initialized NodeInfo Client
func NewClient(options ...remote.Option) Client {
	result := Client{
		options: make([]remote.Option, 0),
	}

	result.With(options...)

	return result
}

// With applies additional remote.Options to every request this Client makes
func (client *Client) With(options ...remote.Option) *Client {
	client.options = append(client.options, options...)
	return client
}

// Load discovers and retrieves the NodeInfo document published by the provided server,
// preferring the newest version that can be read
func (client *Client) Load(server string) (NodeInfo, error) {

	const location = "nodeinfo.Client.Load"

	// All of the requests below share this deadline, unless the caller's options supply their own
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()

	wellknown := NewWellknown()

	if err := client.get(ctx, server+"/.well-known/nodeinfo", &wellknown); err != nil {
		return NewNodeInfo(), derp.Wrap(err, location, "Retrieving /.well-known/nodeinfo")
	}

	// Try each link in order (highest version to lowest)
	for _, link := range newestLinks(wellknown.Links) {

		result := NewNodeInfo()

		if err := client.get(ctx, link.Href, &result); err != nil {
			derp.Report(derp.Wrap(err, location, "Retrieving nodeinfo document"))
			continue
		}

		return result, nil
	}

	// If no valid links were found, return an error
	return NewNodeInfo(), derp.NotFound(location, "No valid nodeinfo links found")
}

// get retrieves one JSON document, within this package's size limit and the provided deadline
func (client *Client) get(ctx context.Context, url string, result any) error {

	const location = "nodeinfo.Client.get"

	// The client's options run last, so a caller can replace either limit
	txn := remote.Get(url).
		WithContext(ctx).
		MaxResponseSize(maxResponseSize).
		With(client.options...).
		Result(result)

	if err := txn.Send(); err != nil {
		return derp.Wrap(err, location, "Sending request")
	}

	return nil
}

// newestLinks returns the first NodeInfo link for each schema version, newest version first,
// and at most maxLinks of them
func newestLinks(links []Link) []Link {

	// Limit to only "nodeinfo" links that lead somewhere
	result := slice.Filter(links, func(link Link) bool {
		return strings.HasPrefix(link.Rel, RelationPrefix) && (link.Href != "")
	})

	// Sort links by version DESCENDING, keeping the published order within each version
	slices.SortStableFunc(result, func(a, b Link) int {
		return compare.String(b.Rel, a.Rel)
	})

	// Keep the first link for each version
	result = slices.CompactFunc(result, func(a, b Link) bool {
		return a.Rel == b.Rel
	})

	// RULE: The remote server wrote this list, so it must not decide how many requests are sent
	return result[:min(len(result), maxLinks)]
}
