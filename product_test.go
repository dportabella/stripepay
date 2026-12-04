package stripepay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// fakeProducts is Stripe with its products and its Checkout Sessions: it keeps the products it is asked to create.
type fakeProducts struct {
	products map[string]string // id -> the JSON a read answers
	created  []url.Values
	sessions []url.Values
}

func newFakeProducts(t *testing.T) (*Client, *fakeProducts) {
	t.Helper()
	f := &fakeProducts{products: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/products/"):
			if body, ok := f.products[strings.TrimPrefix(r.URL.Path, "/v1/products/")]; ok {
				io.WriteString(w, body)
				return
			}
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"resource_missing","message":"No such product"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/products":
			f.created = append(f.created, r.PostForm)
			f.products[r.PostForm.Get("id")] = `{"active":true,"statement_descriptor":"` + r.PostForm.Get("statement_descriptor") + `"}`
			io.WriteString(w, `{}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/checkout/sessions":
			f.sessions = append(f.sessions, r.PostForm)
			io.WriteString(w, `{"id":"cs_test_1"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{Secret: "sk_test_abc", Service: "shop", DisplayName: "Shop", StatementSuffix: "SICENA", SubscriptionDescriptor: "SICENA"})
	if err != nil {
		t.Fatal(err)
	}
	c.SetBaseURL(srv.URL)
	return c, f
}

func descriptorParams() SessionParams {
	p := goodParams()
	p.Description = "Every month"
	p.TaxCode = "txcd_10103001"
	p.Recurring = &Recurring{Interval: "month"}
	return p
}

func TestASubscriptionIsChargedOnAProductThatCarriesTheDescriptor(t *testing.T) {
	c, f := newFakeProducts(t)
	for _, ref := range []string{"ord_1", "ord_2"} {
		p := descriptorParams()
		p.Reference = ref
		if _, err := c.CreateSession(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.created) != 1 {
		t.Fatalf("the same plan is the same product: created %d", len(f.created))
	}
	made := f.created[0]
	for k, want := range map[string]string{"name": "The guide, PDF", "description": "Every month", "tax_code": "txcd_10103001",
		"statement_descriptor": "SICENA", "metadata[" + MetadataService + "]": "shop"} {
		if got := made.Get(k); got != want {
			t.Errorf("product %s = %q, want %q", k, got, want)
		}
	}
	for _, s := range f.sessions {
		if got := s.Get("line_items[0][price_data][product]"); got != made.Get("id") {
			t.Errorf("session product = %q, want %q", got, made.Get("id"))
		}
		if s.Has("line_items[0][price_data][product_data][name]") {
			t.Errorf("a session names one product, not two: %v", s)
		}
	}
	other := descriptorParams()
	other.Description = "Every year"
	if _, err := c.CreateSession(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if len(f.created) != 2 || f.created[1].Get("id") == made.Get("id") {
		t.Errorf("another description is another product: %v", f.created)
	}
}

func TestAOneOffPaymentMakesNoProduct(t *testing.T) {
	c, f := newFakeProducts(t)
	if _, err := c.CreateSession(context.Background(), goodParams()); err != nil {
		t.Fatal(err)
	}
	if len(f.created) != 0 || f.sessions[0].Has("line_items[0][price_data][product]") {
		t.Errorf("one-off payments keep their inline product: %v %v", f.created, f.sessions)
	}
}

func TestAProductSomebodyChangedStopsTheSubscription(t *testing.T) {
	for name, body := range map[string]string{
		"another descriptor": `{"active":true,"statement_descriptor":"OTHER NAME"}`,
		"no descriptor":      `{"active":true,"statement_descriptor":null}`,
		"archived":           `{"active":false,"statement_descriptor":"SICENA"}`,
	} {
		c, f := newFakeProducts(t)
		if _, err := c.CreateSession(context.Background(), descriptorParams()); err != nil {
			t.Fatal(err)
		}
		f.products[f.created[0].Get("id")] = body
		_, err := c.CreateSession(context.Background(), descriptorParams())
		if err == nil || len(f.sessions) != 1 || len(f.created) != 1 {
			t.Errorf("%s: err=%v sessions=%d created=%d", name, err, len(f.sessions), len(f.created))
		}
	}
}

func TestAPriceOfYourOwnCannotTakeTheDescriptorFromTheClient(t *testing.T) {
	c, f := newFakeProducts(t)
	p := descriptorParams()
	p.PriceID = "price_1"
	_, err := c.CreateSession(context.Background(), p)
	if err == nil || !strings.Contains(err.Error(), "SubscriptionDescriptor") || len(f.sessions) != 0 {
		t.Errorf("it has to be refused before any call: %v", err)
	}
}

func TestADescriptorTheStatementCannotCarryIsRefused(t *testing.T) {
	for _, s := range []string{"SICE", "12345", "SI*CENA", " SICENA", "CAFÈ SICENA", strings.Repeat("A", 23)} {
		_, err := New(Options{Secret: "sk_test_x", Service: "shop", DisplayName: "Shop", SubscriptionDescriptor: s})
		if err == nil || !strings.Contains(err.Error(), "SubscriptionDescriptor") {
			t.Errorf("%q should be refused naming SubscriptionDescriptor: %v", s, err)
		}
	}
}
