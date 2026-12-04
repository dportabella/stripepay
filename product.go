package stripepay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// subscriptionProduct returns the id of the Product a subscription with an inline price is charged on when the client sets
// [Options.SubscriptionDescriptor]: Stripe reads the statement line of a subscription from its Product, and a Product made
// inline by the session cannot carry one. The id is made from everything the Product says, so that the same plan is the
// same Product and a different one never changes an existing Product. A missing one is created; one that exists and no
// longer carries the descriptor, or is archived, is an error and is never modified: somebody changed it.
func (c *Client) subscriptionProduct(ctx context.Context, name, description, taxCode string) (string, error) {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.service, c.subDescriptor, name, description, taxCode}, "\x00")))
	id := "sub_product_" + hex.EncodeToString(sum[:12])
	var got struct {
		Active              bool   `json:"active"`
		StatementDescriptor string `json:"statement_descriptor"`
	}
	err := c.get(ctx, "/v1/products/"+url.PathEscape(id), &got)
	if errors.Is(err, ErrNoSuchObject) {
		f := url.Values{}
		f.Set("id", id)
		f.Set("name", name)
		if description != "" {
			f.Set("description", description)
		}
		if taxCode != "" {
			f.Set("tax_code", taxCode)
		}
		f.Set("statement_descriptor", c.subDescriptor)
		f.Set("metadata["+MetadataService+"]", c.service)
		// No idempotency key, as with coupons: the fixed id already stops a second product, and a key would replay the
		// answer for one deleted in the last 24 hours.
		if err := c.post(ctx, "/v1/products", f, "", nil); err != nil {
			return "", fmt.Errorf("stripepay: creating the subscription product %s: %w", id, err)
		}
		return id, nil
	}
	if err != nil {
		return "", fmt.Errorf("stripepay: reading the subscription product %s: %w", id, err)
	}
	if !got.Active || got.StatementDescriptor != c.subDescriptor {
		return "", fmt.Errorf("stripepay: the subscription product %s has to be active with the statement descriptor %q: %+v",
			id, c.subDescriptor, got)
	}
	return id, nil
}
