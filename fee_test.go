package stripepay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPaymentFee(t *testing.T) {
	body := `{"latest_charge":{"balance_transaction":{"fee":147,"currency":"eur"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/payment_intents/pi_1" || r.URL.Query().Get("expand[]") != "latest_charge.balance_transaction" {
			t.Errorf("request: %s", r.URL)
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()
	c, err := New(Options{Secret: "sk_test_x", Service: "test", DisplayName: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	c.SetBaseURL(srv.URL)
	fee, cur, err := c.PaymentFee(context.Background(), "pi_1")
	if err != nil || fee != 147 || cur != "eur" {
		t.Fatalf("%d %q %v", fee, cur, err)
	}
	for _, body = range []string{`{"latest_charge":null}`, `{"latest_charge":{"balance_transaction":null}}`} {
		if _, _, err := c.PaymentFee(context.Background(), "pi_1"); err == nil {
			t.Errorf("%s: a fee that Stripe has not written must be an error", body)
		}
	}
	if _, _, err := c.PaymentFee(context.Background(), ""); err == nil {
		t.Error("no payment_intent must be an error")
	}
}
