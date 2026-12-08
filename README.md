# WhatsApp Collections Sequencer

A free, single-binary tool for Indian MSMEs that chases overdue B2B invoices on a **dunning ladder** — polite, then firm, then final — instead of one ad-hoc message at a time. It says which invoice is owed which message today, writes it with a **UPI pay link for the exact balance still unpaid**, captures a promise to pay and waits, escalates when the promise is missed, and keeps the record of everything that was said.

It runs on your own machine, serves a small web interface from the binary itself, and stores everything in one local JSON file.

**It sends nothing.** There is no WhatsApp API account, no SMS gateway and no outbound network connection of any kind. "Open in WhatsApp" hands the finished text to *your own* WhatsApp on your own number through a `wa.me` link; "Open in SMS" does the same with your phone's messaging app through an `sms:` link. You read it and you press send.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free, open-source tools for small businesses in India and the Philippines.
Explainer: <https://sreenivas-sadhu-prabhakara.github.io/whatsapp-collections-sequencer/>

## What it does

Overdue invoices get chased by whoever remembers, in whatever tone the day produced, with no escalation discipline and no record. Three months later nobody can say whether a customer was reminded twice or five times, what was promised, or who said it.

- **A ladder, not a reminder.** Up to twelve steps, each with its own day (counted from the invoice's due date), its tone, and its own wording for WhatsApp and for SMS. Checked when you save it: steps must be in date order and the tone may only climb, so a ladder can never go back to polite after it has gone firm.
- **A UPI pay link for the exact balance.** Built per invoice from what is *still unpaid*, not the invoice's face value, so a customer who has paid half is asked for half and pays by tapping. Dropped automatically above the per-payment ceiling you have set.
- **A promise to pay stops the clock.** Record the date they gave and the ladder waits until that date plus your grace. Money in on time: the promise was kept, the ladder resumes politely on whatever is left. Nothing in: the promise is **broken**, the next message is due the next day, and the remaining polite steps are skipped.
- **It will not send the whole ladder in one morning.** A quiet gap — three days by default — that no two messages on one invoice may be closer than, counted from the last message *and* the last payment. An invoice entered three months late starts at the bottom rung and climbs.
- **It keeps what was said.** Every entry on every invoice, dated and in order: each message with the exact text that went out, the number it went to and the step it was; every payment; every promise and what became of it; every hold with its reason; every note. One CSV holds the lot.
- **It answers for a day you choose.** Leave the date at today for today's work, or set it forward to see what Monday will ask — nothing recorded, nothing changed.
- **It costs an SMS before you send it.** GSM-7 or UCS-2, units and parts, per step — because one `₹` sign turns a 160-character SMS into 70-character parts.

### Why it does not send for you

A one-person firm cannot get a WhatsApp Business API account approved and a DLT content template registered for every piece of wording before it chases an invoice this afternoon. And a customer of fifteen years should get a reminder from the number they know, not a bulk-sender ID. What actually needs automating is the **discipline** — which invoice, which rung, which day, what words, what happened last time. Pressing send was never the hard part.

The day's list also exports as a CSV carrying your DLT entity ID, header and per-step template IDs, so when you do grow into a bulk provider the ladder comes with you.

## Who it's for

Indian MSMEs with **recurring B2B customers**: component shops, industrial suppliers, printers, fabricators, job workers, distributors, agencies — anyone invoicing the same twenty or forty businesses every month on credit, whose own working capital is sitting in other people's payables, and where the relationship matters enough that the tone of the fourth reminder is a real decision.

It is not a debt-collection service, not a legal notice generator, and not a bulk-messaging platform.

## The named rules it implements

| Rule | What the tool does with it | Basis |
| --- | --- | --- |
| UPI deep link (UPI intent) | Builds `upi://pay?pa=…&pn=…&am=…&cu=INR&tn=…`; payee-only parameters, amount with two decimals and no grouping | **NPCI UPI linking specification** (deep-link / intent form) |
| Merchant-only UPI parameters | Deliberately **not** written — `mc`, `tr`, `mode`, `sign` need a merchant onboarding this tool knows nothing about | NPCI UPI linking specification |
| UPI ID shape | Refuses what is plainly not a virtual payment address (`name@handle`), so a typo is caught before forty messages go out | VPA form; exact rules belong to each PSP |
| Per-payment UPI ceiling | A **user-editable parameter**, default ₹1,00,000, labelled *check current rules*. Above it the pay link is left out and the UPI ID stands alone | Indicative only — categories, banks and NPCI all vary it |
| DLT content templates | Renders each step's SMS wording as a registerable `{#var#}` template, and its WhatsApp wording as a numbered `{{1}}` template | **TRAI Telecom Commercial Communications Customer Preference Regulations, 2018 (TCCCPR 2018)** |
| DLT entity ID and header | Stored and carried into the day's export for your SMS provider; never checked and never used to send | TCCCPR 2018 |
| Links in commercial SMS | Warns whenever an SMS carries a URL, and never puts one there itself — the UPI link goes in the WhatsApp message | URLs in commercial SMS must be whitelisted with your operator — *check current rules* |
| SMS encoding and part count | GSM-7 at 160 characters (153 per part when split); one character outside the alphabet forces UCS-2 at 70 (67 split) | **3GPP TS 23.038**, GSM 7-bit default alphabet |
| `sms:` links | Opens your own messaging app with the number and body filled in, unsent | **RFC 5724**, the `sms` URI scheme |
| WhatsApp click-to-chat | Opens your own WhatsApp on that chat with the message typed in, unsent | WhatsApp `wa.me` click-to-chat link form |
| Indian mobile numbers | Normalises `98765 43210`, `+91-98765-43210`, `09876543210` to `919876543210`; refuses anything that is not ten digits starting 6–9 | Indian mobile numbering |
| Money | Integer **paise** end to end — parsed, stored, compared and formatted; never a binary float | — |
| Dates | Plain calendar days, `YYYY-MM-DD`, no clock and no time zone; imports also read `DD-MM-YYYY` and `DD/MM/YYYY` | — |
| Ladder days (1, 7, 15, 30) and quiet gap (3 days) | **This tool's own convention, not anybody's rule.** Every one editable | — |

Nothing in this tool asserts a DLT message category, a consent position, a sending-hours rule, or a rate of interest. Those are set out below under what it does **not** do.

## Install and run

One binary, nothing outside the Go standard library. With Go 1.25 or later:

```sh
# build it once, then run the binary anywhere
go build -o whatsapp-collections-sequencer .
./whatsapp-collections-sequencer

# or run it straight from the source directory
go run .

# choose a different port or data file
./whatsapp-collections-sequencer -addr 127.0.0.1:8210 -data ~/collections.json

# the checks
gofmt -l .
go vet ./...
go test ./...
```

Then open <http://127.0.0.1:8080/>. It binds to the loopback address, so it is not reachable from your network unless you deliberately change `-addr`.

Start under **Settings & data**: your business name, your UPI ID and your bank details, because those are what `{pay}` becomes in every message. Then add a customer, or import a CSV of invoices:

```csv
customer,invoice,issued,due,amount,mobile
Sample Traders,INV-0042,2026-10-01,2026-10-31,48500,98765 43210
Nandi Hardware,INV-0043,2026-10-04,2026-11-03,"1,12,000.50",9876500000
```

Read the four default steps under **The ladder** and rewrite them in your own words. **Today's messages** is the screen you open every morning.

### What it stores

One JSON file, at the path given by `-data`, printed when the tool starts and shown in the interface. It holds your settings, your ladder, your customers with their mobile numbers, your invoices and every entry on them. It is written with owner-only permissions and replaced atomically — a temporary file in the same directory, flushed, then renamed over the old one — so an interrupted write cannot corrupt what you already had. Back it up by copying that one file, and treat it as confidential: it is your sales ledger plus your customers' phone numbers.

Nothing leaves your machine. The interface is embedded in the binary, the tool binds to loopback, it answers only to `localhost` or a bare IP address, it refuses a change that did not come from its own page, and it makes **no outbound network call of any kind** — no account, no telemetry, no analytics, no update check, no third-party script or font, no messaging gateway.

## Scope and accuracy

**This tool sends nothing and contacts nobody.** Everything that goes out is sent by you, from your number, after you have read it. You remain the sender for every purpose, including every rule about commercial communication that applies to you.

**It knows only what you typed in.** An invoice you did not add cannot be chased, a payment you did not record keeps the invoice overdue, and a due date typed wrongly stays wrong. Nothing here is reconciled against a bank account, an accounting system or a GST return.

What it deliberately does **not** do:

- **It does not decide your DLT category, consent position or sending hours.** Whether a payment reminder is promotional, service or transactional under TCCCPR 2018 decides the consent and timing rules that apply to it, and that is settled between you and your telecom operator. The tool asserts no category and schedules only by the no-send weekdays and holidays you set. *Check current rules.*
- **It computes no interest and no penalty.** The Micro, Small and Medium Enterprises Development Act, 2006 gives an MSME supplier a statutory right to interest on a buyer's delayed payment, at a rate tied to the Reserve Bank of India's bank rate. This tool asserts no rate and works out no figure: that calculation has its own conditions on who qualifies and from what date, and getting it wrong in a message you send a customer is worse than not mentioning it. Work it out and type it in.
- **It does not assert a UPI limit.** The ₹1,00,000 default is indicative and editable, labelled *check current rules*, and it changes nothing except whether a pay link is included. Confirm the limits that apply to you with your bank.
- **It does not send, schedule or queue anything on a server.** There is nothing to run overnight; it is a tool you open in the morning.
- **It does not grade your customers.** No credit score, no days-sales-outstanding, no ageing buckets. The summary shows what is outstanding, what is overdue and what has been promised.
- **It does not take an entry out of the middle of an invoice's history.** Only the last one can be undone — the fix for a payment keyed against the wrong invoice. Rewriting the record of what was said would defeat the point of keeping it.
- **It is not legal advice and not a debt-collection service.**

## Repository layout

```
main.go                      flags, the listener, the embedded interface
server.go                    the JSON API over loopback, same-origin only
store.go                     one JSON file, copy-on-write, atomic save
internal/dunning/            the rules — pure, no clock, no file, no network
  date.go money.go           calendar days; integer paise
  ladder.go                  steps, tones, templates, DLT and WhatsApp forms
  paylink.go                 UPI deep link, wa.me and sms: links, mobile numbers
  sms.go                     GSM-7 / UCS-2 encoding and part count
  book.go                    settings, customers, invoices, the history
  assess.go                  where an invoice stands, what it is owed, when
  csv.go                     import, the log, the day's list
web/                         the local interface
docs/                        the GitHub Pages explainer
```

Every rule lives in `internal/dunning`, which has no clock and no I/O: "today" is passed in, so every schedule, promise and escalation is tested on a fixed date. The interface works nothing out for itself — it draws what the API answers — so there is no second copy of the ladder logic to drift out of step with the tested one.

MIT licensed.
