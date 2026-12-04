package stripepay

import (
	"context"
	"strings"
	"testing"
)

func TestOnlyOneOffPaymentsCarryTheStatementSuffix(t *testing.T) {
	f := newFakeStripe(t, `{"id":"cs_test_1"}`)
	c, err := New(Options{Secret: "sk_test_abc", Service: "shop", DisplayName: "Shop", StatementSuffix: "SICENA"})
	if err != nil {
		t.Fatal(err)
	}
	c.SetBaseURL(f.srv.URL)
	for name, tc := range map[string]struct {
		recurring *Recurring
		want      string
	}{"one-off": {nil, "SICENA"}, "subscription": {&Recurring{Interval: "month"}, ""}} {
		p := goodParams()
		p.Recurring = tc.recurring
		if _, err := c.CreateSession(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if got := f.form.Get("payment_intent_data[statement_descriptor_suffix]"); got != tc.want {
			t.Errorf("%s: suffix = %q, want %q", name, got, tc.want)
		}
		if f.form.Has("payment_intent_data[statement_descriptor]") {
			t.Errorf("%s: a card payment cannot override the whole descriptor", name)
		}
	}
}

func TestWithoutASuffixNothingAboutTheStatementIsSent(t *testing.T) {
	f := newFakeStripe(t, `{"id":"cs_test_1"}`)
	c, err := New(Options{Secret: "sk_test_abc", Service: "shop", DisplayName: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	c.SetBaseURL(f.srv.URL)
	if _, err := c.CreateSession(context.Background(), goodParams()); err != nil {
		t.Fatal(err)
	}
	if f.form.Has("payment_intent_data[statement_descriptor_suffix]") {
		t.Errorf("nothing was asked for: %v", f.form)
	}
}

func TestASuffixTheStatementCannotCarryIsRefused(t *testing.T) {
	for _, s := range []string{"   ", " SICENA", "12345", "SI*CENA", "SI<CENA", `SI"CENA`, "SI'CENA", `SI\CENA`, "CAFÈ", "ELEVENCHARS"} {
		_, err := New(Options{Secret: "sk_test_x", Service: "shop", DisplayName: "Shop", StatementSuffix: s})
		if err == nil || !strings.Contains(err.Error(), "StatementSuffix") {
			t.Errorf("%q should be refused naming StatementSuffix: %v", s, err)
		}
	}
	for _, s := range []string{"S", "SICENA", "TEN CHARS1"} {
		if _, err := New(Options{Secret: "sk_test_x", Service: "shop", DisplayName: "Shop", StatementSuffix: s}); err != nil {
			t.Errorf("%q should be accepted: %v", s, err)
		}
	}
}
