# stripepay

A small Go library for Stripe Checkout: open a payment, register the webhook, and — above
all — **decide whether a payment really is yours**.

```bash
go get github.com/dportabella/stripepay
```

## Why it exists

A Stripe account can be shared by several projects, and **Stripe delivers every event to
every endpoint on the account**, not just to the one belonging to the project that made the
sale. That means three things it is easy to miss:

1. A session being paid **does not mean it is yours**.
2. `checkout.session.completed` having arrived **does not mean the money is there**: with a
   deferred payment method, Stripe closes the session first.
3. The reference matching **does not mean the amount matches**: the reference is fixed when
   the session is created, and the amount is decided by the session.

And the other way round: the neighbouring project's payment will reach your handler every
day, and **it is not an incident**. Treating it as an error means a false alarm on every one
of their sales.

[`Client.Check`](check.go) is the answer to all four, and it is the reason this package
exists. The rest is the minimum API wrapper needed to get there.

## How it is used

**Opening a payment.** The reference is required and has to be unguessable: it is the
identifier of your own row (the order, the booking), and the whole verification hangs off it.

```go
c, err := stripepay.New(stripepay.Options{
    Secret:        keys.Secret,        // sk_… or rk_…
    WebhookSecret: keys.WebhookSecret, // whsec_…
    Service:       "shop",             // who you are inside the account
    DisplayName:   "The Shop",         // the name at the top of the payment page
})

s, err := c.CreateSession(ctx, stripepay.SessionParams{
    Reference:   order.ID,
    Name:        "The guide, PDF",
    AmountCents: 3900,
    Currency:    "EUR",
    TaxBehavior: stripepay.TaxInclusive,
    Locale:      "fr",
    SuccessURL:  base + "/stripe_callback?session_id=" + stripepay.SessionIDPlaceholder,
    CancelURL:   base + "/guides/",
    Metadata:    map[string]string{"product": order.Product},
})
// s.URL is where the buyer is sent.
```

**The name on the payment page.** `Options.DisplayName` is shown at the top of every payment page the client creates
(`branding_settings[display_name]`): on an account shared by several projects, each one shows its own brand instead of the
account's public name. It changes the top of the page only: the account's name still appears in the terms and on the receipts.
It is **required**. The one alternative, said explicitly with `KeepAccountName: true`, is to show the name of the account being
charged, which is what a multi-tenant service does when it charges into a tenant's own account (its own key, or
`Options.Account`); setting both, or neither, makes `New` fail. The request that carries it, and only that one, sends
`Stripe-Version: 2025-09-30.clover`, the first version that has the parameter, so it works whatever the account's default is.

**The line on the card statement.** `Options.StatementSuffix` ends it for every one-off payment the client opens
(`payment_intent_data[statement_descriptor_suffix]`): the buyer reads `PREFIX* SUFFIX`, with the account's shortened
descriptor as the prefix, instead of the account's full static descriptor. It is a parameter of each payment; the account is
not touched. At most 10 characters (what always fits after any prefix), printable ASCII with at least one letter and none of
``< > \ ' " *``; anything else makes `New` fail. A subscription never carries it, because Stripe creates its charges itself: for those there is
`Options.SubscriptionDescriptor`, the **whole** line (5 to 22 characters, same character rules), which Stripe reads from the
invoice or from the Product. With it, a subscription with an inline price is charged on a Product that carries it, created on
first use under an id made from the service, the descriptor, the name, the description and the tax code; one that was changed
or archived by hand stops the session. A subscription on a `PriceID` is refused with the option set: set
`statement_descriptor` on that price's Product yourself and leave the option out. Neither touches the account's settings.
Non-card payments show the static descriptor. See
[Stripe: statement descriptors](https://docs.stripe.com/get-started/account/statement-descriptors). Adding or changing it
changes the request of a session: opening again a session first asked for less than 24 hours earlier with the same
idempotency key is refused by Stripe.

**Asking the buyer one more thing.** `CustomFields` puts up to three extra questions on the
payment page — a billing address for a proper invoice, a purchase order number — for what
only the buyer can tell you and Stripe does not ask for by itself. The answers come back on
the paid session.

```go
CustomFields: []stripepay.CustomField{{
    Key:   "billingaddress",
    Label: "Billing address (only if you want an invoice)",
    Optional: true, MaxLength: 200,
}},

// …once it is paid:
address := s.CustomField("billingaddress")
```

The label goes out as written: a session is one buyer's payment page, so it is the caller
who writes it in the language that page is in (`Locale`). Make them optional unless everyone
has to answer: a field that only some buyers need blocks the payment of all the others.

**Text on the payment page.** `CustomText` adds a short message under the pay button
(`Submit`), after it (`AfterSubmit`), by the shipping address or by the terms checkbox. Use it
when the terms and the receipt carry an account name the buyer does not know (say who sells it
and how to reach you). Each message is at most 1,200 characters (checked before the
call) and Stripe renders Markdown links and bold in it.

```go
CustomText: stripepay.CustomText{Submit: "Acme is a product of Example Ltd. Questions: help@example.com."},
```

**Taking a commission (Stripe Connect, direct charges).** `Options.Account` (`acct_…`) makes the client act on a
CONNECTED account with the platform's key: every call carries the `Stripe-Account` header, so the sessions, payments and
refunds live in the connected account, which is the merchant (it sees them in its own dashboard and pays Stripe's fees).
`SessionParams.ApplicationFeeCents` is the platform's commission on a payment (one-off only, smaller than the amount; 0 takes
none); refund it with `RefundParams.RefundApplicationFee`. A platform receives every connected account's events on ONE
endpoint created with `EnsureRequest{Connect: true}`; each event carries `account`, and the `Handler` only takes the events of
its client's own account (a client without an `Account` takes only events without one).

**Receiving the webhook.** [`Handler`](webhook.go) does the whole path: it reads the body
without parsing it, checks its signature, silently drops what belongs to the neighbour,
**re-reads the session from the API**, calls you, records the event as handled **only when
your work went well**, and answers 200. Whatever could go well another time is answered 500,
so Stripe sends the event again: your work has to be idempotent. A verdict of `Check` or
`CheckInvoice` is reported and not asked for again. Keep the work short (Stripe waits for the
answer before redirecting the buyer); what is slow goes to a queue of yours.

```go
h := &stripepay.Handler{
    Client: c,
    Handled:     store.WebhookHandled,     // your own table: is the event in it?
    MarkHandled: store.MarkWebhookHandled, // called only after the work went well
    On: map[string]func(context.Context, *stripepay.Event, *stripepay.Session) error{
        "checkout.session.completed": func(ctx context.Context, ev *stripepay.Event, s *stripepay.Session) error {
            row, err := store.ByReference(ctx, s.ClientReferenceID)
            if err != nil {
                return err
            }
            if err := c.Check(s, stripepay.Expectation{
                Reference:   row.ID,
                Currency:    row.Currency,
                MinNetCents: row.AmountCents,
            }); err != nil {
                return err // see "The verdicts"
            }
            return deliver(ctx, row, s)
        },
    },
    OnError: alertTheAdmin,
}
mux.Handle("POST /webhook/stripe", h)
```

**Registering the webhook endpoint**, from a command of your own rather than by hand on the
Stripe dashboard:

```go
res, err := c.EnsureEndpoint(ctx, stripepay.EnsureRequest{
    URL:         base + "/webhook/stripe",
    Description: "Shop",
    Events:      []string{"checkout.session.completed", "checkout.session.expired"},
    HaveSecret:  keys.WebhookSecret != "",
})
// res.Mode says which mode was acted on: always show it.
// res.Secret is only filled in when the endpoint has just been created, and Stripe never
// shows it again.
```

It leaves the account with a single endpoint pointing at your URL, subscribed to exactly the
events you ask for, with **no API version pinned**, and it corrects the event list if it has
drifted. If an endpoint is already there and you do not hold its secret it refuses to touch
it, because deleting a webhook endpoint is a decision for whoever owns the account.
[`StaleEndpoints`](endpoint.go) finds the ones left behind pointing at your own server, and
[`SetEndpointEnabled`](endpoint.go) turns one off without deleting it. Those two are for the
failure that actually happens when a service moves between modes: endpoints are per mode, the
one you left does not go away on its own, and on a shared account it keeps receiving the other
projects' events of that mode and rejecting every one of them, because your server no longer
knows its signing secret. Disabling rather than deleting keeps the secret alive, so moving
back is one call and not a new secret.

**Closing a page** that must not take a payment any more, before opening another one for the same thing:

```go
s, err := c.ExpireSession(ctx, row.SessionID)
// err: the old page may still take a payment, so do not open another.
// s.Status == "complete": somebody finished on it; verify it as on the return page.
```

**What Stripe kept** from a payment, which it does not give back on a refund (to pass it on to the buyer, who has to be told before paying):

```go
fee, currency, err := c.PaymentFee(ctx, s.PaymentIntent) // an error while Stripe has not written it yet: ask again later
```

## Subscriptions

A session with `Recurring` is a **subscription**: `AmountCents` is the price of one period,
charged now and again at the end of every period until it is cancelled.

```go
s, err := c.CreateSession(ctx, stripepay.SessionParams{
    Reference:   plan.ID,
    Name:        "Backups, every three months",
    AmountCents: 1900,
    Currency:    "EUR",
    TaxBehavior: stripepay.TaxInclusive,
    Recurring:   &stripepay.Recurring{Interval: "month", Count: 3},
    SuccessURL:  base + "/paid?session_id=" + stripepay.SessionIDPlaceholder,
    CancelURL:   base + "/plans/",
})
```

**The first period** comes back as `checkout.session.completed`, checked as ever, with
`Expectation{Subscription: true}` (the default, `false`, still accepts one-off payments only:
a project that sells none is not affected). The session now carries `Subscription` and
`Customer`; keep both in your row.

**Every period after that** is an `invoice.paid` event, and the things that go wrong are
`invoice.payment_failed` (the renewal failed and Stripe will retry), `customer.subscription.updated`
and `customer.subscription.deleted`. They are not about a session, so they have their own map in
the handler, which re-reads the subscription and the invoice from the API and silently drops a
neighbour's, as it does for a session:

```go
h.OnSubscription = map[string]func(context.Context, *stripepay.Event, *stripepay.SubscriptionEvent) error{
    "invoice.paid": func(ctx context.Context, ev *stripepay.Event, e *stripepay.SubscriptionEvent) error {
        row, err := store.ByReference(ctx, e.Subscription.Reference())
        if err != nil {
            return err
        }
        if err := c.CheckInvoice(e.Invoice, e.Subscription, stripepay.InvoiceExpectation{
            Reference: row.ID, Currency: row.Currency, MinNetCents: row.PeriodCents,
        }); err != nil {
            return err // the same verdicts as Check
        }
        return extendUntil(ctx, row, e.Invoice.PaidThrough())
    },
    "customer.subscription.deleted": func(ctx context.Context, ev *stripepay.Event, e *stripepay.SubscriptionEvent) error {
        return endPlan(ctx, e.Subscription.Reference())
    },
}
```

Register those events with `EnsureEndpoint` too. The **mark and the reference are also written
on the subscription** (`subscription_data[metadata]`), because that is the object these events
carry: without them there would be no way to tell a neighbour's renewal from yours.

`CancelSubscription` (at the end of the period, or now), `ResumeSubscription` (take back a
cancellation while the period lasts) and `PortalSession` (Stripe's own page for the customer to
change the card, see the invoices and cancel; it has to be switched on once in the dashboard,
in each mode) are the rest. Deferred payment methods stay refused for subscriptions too.

Stripe moved some fields in API version 2025-04-30 (the subscription of an invoice went under
`parent`, the end of the period under the items, the tax became a list). No read pins a version
here, so both shapes are read: use `Invoice.SubscriptionID()`, `Invoice.NetCents()`,
`Subscription.PeriodEnd()`.

**An amount that changes, and a first charge on a day of your choice.** `Recurring.TrialEnd` takes the card now and
starts the charges at that date, and every renewal follows the same date, so "the 1st of the month" is a `TrialEnd` on the 1st.
`Recurring.UpfrontCents` charges the first period now besides: the session is then paid for that amount and the renewals wait.
With only a `TrialEnd` the session ends `no_payment_required`, which `Check` accepts only when you say
`Expectation{Subscription: true, Trial: true}`. For an amount that varies from one period to the next, give the subscription a
base price and, when `invoice.created` announces a renewal (a draft for about an hour), add the difference with
`AddInvoiceItem` (negative to charge less); then check the paid invoice against what you meant to charge that time. Subscribe the
endpoint to `invoice.created` as well.

What it does not do: dunning (what to do while a renewal is `past_due`), proration, trials,
coupons, how long to wait before ending access. Those are the application's decisions.

**Prices and coupons you manage in the dashboard.** `SessionParams.PriceID` charges an existing Stripe Price
(`price_…`) instead of an inline `price_data`, so the Product and Price are real dashboard objects (lookup keys,
reporting); `AmountCents` and `Currency` are still given, as what you expect to be charged. `SessionParams.CouponID`
applies an existing coupon (Stripe enforces its redemption limit); `Check` does not know about it, so pass the
discounted amount as `Expectation.MinNetCents`.
`EnsureCoupon` creates a percentage coupon under your own id (once per payment, no redemption limit, no expiry) if it is
missing, and fails if the one in the account says something else: it never modifies it.

## The verdicts

`Check` returns `nil` when you may deliver. Otherwise it returns a `*CheckError` wrapping a
reason, and **the difference between the reasons decides what to do**:

| Reason | What it is | What to do |
|---|---|---|
| `ErrForeign` | A sale of another project on the same account. | **Nothing, and alert nobody.** Alerting would be a false alarm on every one of their sales. |
| `ErrNotPaid` | The session is open: it is being paid. | Nothing. It will arrive. |
| `ErrExpired` | It expired without being paid. | Nothing. |
| `ErrDeferred` | Stripe closed the session without the money being there. | Do not deliver, and look into it: a deferred payment method has been enabled on the dashboard. |
| `ErrNotPayment`, `ErrNotSubscription`, `ErrReference`, `ErrCurrency`, `ErrAmount`, `ErrNoPaymentRequired` | One of **your own** sessions that does not add up. | Do not deliver, and **alert**: either it is your bug, or somebody is playing with you. |

```go
var bad *stripepay.CheckError
switch {
case errors.Is(err, stripepay.ErrForeign):
    return nil // silence
case errors.As(err, &bad):
    alertTheAdmin(bad.Error())
}
```

**The language of the payment page** has to be one Stripe accepts, and the list is not
obvious: it has no Catalan, no Basque, no Welsh. `Locale("ca")` returns `"auto"` (the
browser decides) rather than something Stripe refuses, `Locale("pt-PT")` returns `"pt"`, and
`CreateSession` fails outright on a locale Stripe does not know — because otherwise that is
a 400 that only shows up in production, and only for the language nobody tested with. If a
language Stripe lacks has speakers who read another one perfectly well, map it explicitly in
your application: it knows its audience, the library does not.

`Client.Session` tells one more case apart, because it leads to a different decision:
`ErrNoSuchObject` means the session **does not exist** (an invented identifier, or one from
another account or another mode), and it must not be confused with "Stripe is not
answering". Conflating them is how a return page handed an invented identifier ends up
claiming a payment is being confirmed.

## Deferred payments are never accepted

That is a decision, not a limitation. With SEPA Direct Debit, Boleto, Konbini or Multibanco,
Stripe closes the session and the money arrives days later, or never; whoever believes the
event ships what they sell for free. Here it is blocked **at both ends**:

- `CreateSession` asks only for methods that pay on the spot (by default card — with Apple
  Pay and Google Pay inside it — and Link), and **refuses** to create a session that
  includes any deferred one;
- `Check` returns `ErrDeferred` if one arrives anyway.

The second layer is there because the first depends on the project passing the list, and the
list of methods enabled on an account is changed with one click on the Stripe dashboard,
outside your repository.

## Design decisions, and why

**It does not use `stripe-go`, the official library.** Three reasons, none of them cosmetic:

- `stripe-go` keeps the API key in a **package-level global** (`stripe.Key`). A process that
  charges for more than one account — a multi-tenant service with one key per tenant, or one
  key per mode — cannot use that without contortions. Here the `Client` is explicit and
  there is no global state.
- `stripe-go` **rejects every event** the day the API version pinned on the webhook endpoint
  is not exactly the one it expects. That forces you to pin an `api_version` when you
  register the endpoint and to keep it in step with the library. Here no endpoint pins one: we
  read the fields we ask for and Stripe's forward compatibility is enough. The only version
  sent is on the request that creates a session with a display name (above).
- The surface most applications use is five calls (a few more with subscriptions). The official library's dependency tree,
  for five calls, does not pay for itself.

**Stripe Tax is off by default.** `automatic_tax` is what switches it on, and it costs 0.5 %
of every sale. If the price is advertised tax-inclusive there is nothing to compute at
payment time, and the breakdown and the invoice have to be produced elsewhere anyway. The
combination that **does** fail is `TaxExclusive` without `AutomaticTax`: that would mean the
price is the net amount and nobody adds the tax, which is quietly undercharging.

**The webhook delivers, not the return page.** Stripe's documentation is explicit: "You
can't rely on triggering fulfillment only from your Checkout landing page, because your
customers aren't guaranteed to visit that page." The return page may run the same idempotent
verification so the buyer does not have to wait, but the event is the authority.

**200 only when the work is done.** Until v1.13 the handler claimed the event and answered
200 before doing the work, so a network error while re-reading the session, or a database that
did not answer, lost the event for good: Stripe never sent it again and only a log line said so.
Answering after the work costs the buyer a little time on the redirect and buys Stripe's own
retries, for three days. The price is on the project: the work must be idempotent.

**Upgrading from v1.13:** `Seen` (which claimed) is replaced by `Handled` (which only reads) and
`MarkHandled`; `Background` is gone. A project that did slow work in the background now puts it
in a queue of its own and returns an error when it cannot.

## The tests are the contract

[`testdata/sessions.json`](testdata/sessions.json) is a list of Stripe sessions with the
verdict each one must produce, and `TestEveryVerdictHasAVector` will not let a verdict be
added without a vector exercising it. If a twin of this library is ever written in another
language, it has to produce **exactly** these verdicts for **exactly** these bodies; it is
the only way two implementations do not drift apart in silence.

[`Sign`](webhook.go) signs a body the way Stripe would, so that the signature header does
not have to be built by hand in every project: that is how you end up testing signatures
that are not the real ones.

```bash
go test ./...
go test -cover ./...
```

## What it does NOT do, and will not

VAT arithmetic and legal invoices, your orders or bookings table, generating the unguessable
reference, and what gets delivered when a payment is good. All of that is each
application's own business. This library only says **whether the money is there and whether
it is yours**.

## Licence

MIT.
