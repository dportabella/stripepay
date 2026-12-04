package stripepay

import (
	"context"
	"fmt"
	"net/url"
)

// PaymentFee is what Stripe kept from the charge of a PaymentIntent, in the smallest unit of the account's currency, which is returned with it. Stripe does not give this fee back when
// the payment is refunded, so a service that passes it on to the buyer has to know it. It is one extra API call. A charge whose balance transaction Stripe has not written yet (it can take
// a moment, and longer for some payment methods) is an error: ask again later.
func (c *Client) PaymentFee(ctx context.Context, paymentIntent string) (fee int64, currency string, err error) {
	if !c.Enabled() {
		return 0, "", fmt.Errorf("stripepay: this client has no key")
	}
	if paymentIntent == "" {
		return 0, "", fmt.Errorf("stripepay: the payment_intent is required")
	}
	var pi struct {
		LatestCharge *struct {
			BalanceTransaction *struct {
				Fee      int64  `json:"fee"`
				Currency string `json:"currency"`
			} `json:"balance_transaction"`
		} `json:"latest_charge"`
	}
	if err := c.get(ctx, "/v1/payment_intents/"+url.PathEscape(paymentIntent)+"?expand[]=latest_charge.balance_transaction", &pi); err != nil {
		return 0, "", err
	}
	if pi.LatestCharge == nil || pi.LatestCharge.BalanceTransaction == nil {
		return 0, "", fmt.Errorf("stripepay: Stripe has no balance transaction yet for %s", paymentIntent)
	}
	return pi.LatestCharge.BalanceTransaction.Fee, pi.LatestCharge.BalanceTransaction.Currency, nil
}
