package dunning

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
)

func TestRenderWhatsApp(t *testing.T) {
	b, id := testBook(t)
	text, warnings := b.Render(*b.invoice(id), b.Ladder[0], WhatsApp, "2026-11-03")
	want := "Hello Mr Verma, a gentle reminder from Asha Castings: invoice AC/26-27/041 for ₹50,000 was due on 2 Nov 2026, and ₹50,000 is showing as unpaid. If it has already been paid, please ignore this and share the payment reference.\n\n" +
		"UPI ID: asha@okhdfcbank\n" +
		"Pay ₹50,000 by UPI: upi://pay?pa=asha@okhdfcbank&pn=Asha%20Castings&am=50000.00&cu=INR&tn=Invoice%20AC%2F26-27%2F041\n\n" +
		"Thank you."
	if text != want {
		t.Errorf("\n got %q\nwant %q", text, want)
	}
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings: %v", warnings)
	}
}

func TestRenderAsksForTheBalanceNotTheInvoiceValue(t *testing.T) {
	b, id := testBook(t)
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-01", Amount: 12_345_50}, "2026-11-01"))
	text, _ := b.Render(*b.invoice(id), b.Ladder[0], WhatsApp, "2026-11-04")
	for _, want := range []string{"for ₹50,000 was due", "₹37,654.50 is showing as unpaid", "&am=37654.50&"} {
		if !strings.Contains(text, want) {
			t.Errorf("message lacks %q:\n%s", want, text)
		}
	}
}

func TestRenderSMSIsShortPlainAndLinkFree(t *testing.T) {
	b, id := testBook(t)
	b.Settings.BankDetails = "HDFC 50200012345678 IFSC HDFC0001234"
	for i, step := range b.Ladder {
		text, warnings := b.Render(*b.invoice(id), step, SMS, "2026-11-03")
		count := CountSMS(text)
		if count.Encoding != "GSM-7" || count.Parts != 1 {
			t.Errorf("step %d SMS is %s in %d parts: %q", i+1, count.Encoding, count.Parts, text)
		}
		if strings.Contains(text, "://") || !strings.Contains(text, "UPI ID asha@okhdfcbank") {
			t.Errorf("step %d SMS should carry the UPI ID and no link: %q", i+1, text)
		}
		if len(warnings) != 0 {
			t.Errorf("step %d warnings: %v", i+1, warnings)
		}
	}
	text, _ := b.Render(*b.invoice(id), b.Ladder[0], SMS, "2026-11-03")
	if want := "Asha Castings: reminder - invoice AC/26-27/041 for Rs.50,000 was due on 2 Nov 2026. UPI ID asha@okhdfcbank. Please ignore if paid."; text != want {
		t.Errorf("\n got %q\nwant %q", text, want)
	}
}

func TestRenderAboveTheUPILimitLeavesTheLinkOut(t *testing.T) {
	b, _ := testBook(t)
	b.Settings.BankDetails = "HDFC 50200012345678 IFSC HDFC0001234"
	big, err := b.PutInvoice(Invoice{CustomerID: b.Customers[0].ID, Number: "AC/26-27/099", DueOn: "2026-11-02", Amount: 2_50_000_00})
	must(t, err)
	text, warnings := b.Render(big, b.Ladder[0], WhatsApp, "2026-11-03")
	if strings.Contains(text, "upi://") {
		t.Errorf("a pay link for more than the limit would be refused by the payer's app:\n%s", text)
	}
	if !strings.Contains(text, "UPI ID: asha@okhdfcbank") || !strings.Contains(text, "Bank transfer: HDFC 50200012345678 IFSC HDFC0001234") {
		t.Errorf("the UPI ID and bank details should still be there:\n%s", text)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "₹1,00,000") {
		t.Errorf("warnings = %v", warnings)
	}
	// Exactly at the limit is inside it; with the check off there is no limit.
	b.Settings.UPILimit = 2_50_000_00
	if text, _ := b.Render(big, b.Ladder[0], WhatsApp, "2026-11-03"); !strings.Contains(text, "&am=250000.00&") {
		t.Error("a balance equal to the limit should get its link")
	}
	b.Settings.UPILimit = 0
	if text, _ := b.Render(big, b.Ladder[0], WhatsApp, "2026-11-03"); !strings.Contains(text, "upi://pay") {
		t.Error("limit 0 means no check")
	}
}

func TestRenderWarnsWhenItCannotSayHowToPay(t *testing.T) {
	b, id := testBook(t)
	b.Settings.UPIID, b.Settings.Business = "", ""
	customer := b.Customers[0]
	customer.Mobile, customer.Contact = "", ""
	_, err := b.PutCustomer(customer)
	must(t, err)
	text, warnings := b.Render(*b.invoice(id), b.Ladder[0], WhatsApp, "2026-11-03")
	if len(warnings) != 3 {
		t.Errorf("want warnings for no pay details, no business name, no mobile; got %v", warnings)
	}
	if strings.Contains(text, "{") || strings.Contains(text, "\n\n\n") || !strings.HasPrefix(text, "Hello Verma Auto Parts,") {
		t.Errorf("no placeholder, no gap where {pay} was, and the customer name where there is no contact:\n%q", text)
	}
}

func TestOverdueWording(t *testing.T) {
	b, id := testBook(t)
	step := Step{WhatsApp: "{overdue}", SMS: "{overdue}"}
	for day, want := range map[Date]string{"2026-11-02": "0 days", "2026-11-03": "1 day", "2026-11-14": "12 days"} {
		if got, _ := b.Render(*b.invoice(id), step, SMS, day); !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q, want %q", day, got, want)
		}
	}
}

func TestRecordSentKeepsExactlyWhatWasSaid(t *testing.T) {
	b, id := testBook(t)
	must(t, b.Record(id, Event{Kind: EventSent, On: "2026-11-03", StepKey: "friendly"}, "2026-11-03"))
	ev := b.invoice(id).Events[0]
	if ev.StepName != "Friendly reminder" || ev.Tone != Polite || ev.Channel != WhatsApp || ev.To != "919876543210" || ev.Amount != 50_000_00 {
		t.Errorf("sent entry: %+v", ev)
	}
	if !strings.Contains(ev.Text, "upi://pay?pa=asha@okhdfcbank") {
		t.Errorf("the entry should hold the message as sent: %q", ev.Text)
	}
	// An edited message is recorded as edited.
	must(t, b.Record(id, Event{Kind: EventSent, On: "2026-11-09", StepKey: "follow-up", Text: "  Vermaji, payment kab tak?  "}, "2026-11-09"))
	if got := b.invoice(id).Events[1].Text; got != "Vermaji, payment kab tak?" {
		t.Errorf("edited text = %q", got)
	}
}

func TestRecordRefusals(t *testing.T) {
	today := Date("2026-11-20")
	cases := []struct {
		name  string
		setup func(b *Book, id string)
		ev    Event
	}{
		{"step out of order", nil, Event{Kind: EventSent, On: "2026-11-03", StepKey: "final"}},
		{"nothing due yet", nil, Event{Kind: EventSent, On: "2026-11-01", StepKey: "friendly"}},
		{"during a promise", func(b *Book, id string) {
			_ = b.Record(id, Event{Kind: EventPromise, On: "2026-11-03", PromiseOn: "2026-11-15"}, today)
		}, Event{Kind: EventSent, On: "2026-11-05", StepKey: "friendly"}},
		{"on hold", func(b *Book, id string) {
			_ = b.Record(id, Event{Kind: EventHold, On: "2026-11-03", Note: "dispute"}, today)
		}, Event{Kind: EventSent, On: "2026-11-05", StepKey: "friendly"}},
		{"in the future", nil, Event{Kind: EventPayment, On: "2026-11-21", Amount: 100}},
		{"before the invoice was issued", nil, Event{Kind: EventPayment, On: "2026-10-01", Amount: 100}},
		{"before the last entry", func(b *Book, id string) {
			_ = b.Record(id, Event{Kind: EventNote, On: "2026-11-10", Note: "called"}, today)
		}, Event{Kind: EventPayment, On: "2026-11-09", Amount: 100}},
		{"payment of nothing", nil, Event{Kind: EventPayment, On: "2026-11-05"}},
		{"payment above the balance", nil, Event{Kind: EventPayment, On: "2026-11-05", Amount: 50_000_01}},
		{"promise with no date", nil, Event{Kind: EventPromise, On: "2026-11-05"}},
		{"promise for a past date", nil, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-04"}},
		{"promise above the balance", nil, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-09", Amount: 60_000_00}},
		{"hold with no reason", nil, Event{Kind: EventHold, On: "2026-11-05"}},
		{"release when not held", nil, Event{Kind: EventRelease, On: "2026-11-05"}},
		{"empty note", nil, Event{Kind: EventNote, On: "2026-11-05"}},
		{"unknown kind", nil, Event{Kind: "threat", On: "2026-11-05"}},
	}
	for _, c := range cases {
		b, id := testBook(t)
		if c.setup != nil {
			c.setup(b, id)
		}
		before := len(b.invoice(id).Events)
		if err := b.Record(id, c.ev, today); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
		if len(b.invoice(id).Events) != before {
			t.Errorf("%s: a refused entry was still written", c.name)
		}
	}
	b, _ := testBook(t)
	if err := b.Record("inv999", Event{Kind: EventNote, Note: "x"}, today); err == nil {
		t.Error("an entry on an invoice that does not exist was accepted")
	}
}

func TestPaidInvoiceTakesNoPromiseOrMessage(t *testing.T) {
	b, id := testBook(t)
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-05", Amount: 50_000_00}, "2026-11-05"))
	for _, ev := range []Event{
		{Kind: EventSent, StepKey: "friendly"},
		{Kind: EventPromise, PromiseOn: "2026-11-09"},
		{Kind: EventHold, Note: "why"},
		{Kind: EventPayment, Amount: 1},
	} {
		if err := b.Record(id, ev, "2026-11-06"); err == nil {
			t.Errorf("%s accepted on a paid invoice", ev.Kind)
		}
	}
}

func TestUndoTakesBackOnlyTheLastEntry(t *testing.T) {
	b, id := testBook(t)
	send(t, b, id, "2026-11-03")
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-04", Amount: 50_000_00}, "2026-11-04"))
	undone, err := b.Undo(id)
	must(t, err)
	if undone.Kind != EventPayment || at(b, id, "2026-11-04").Balance != 50_000_00 {
		t.Errorf("undo removed %s", undone.Kind)
	}
	_, err = b.Undo(id)
	must(t, err)
	if _, err := b.Undo(id); err == nil {
		t.Error("undo on an empty history should be refused")
	}
	expect(t, at(b, id, "2026-11-03"), StatusDue, "friendly", "2026-11-03")
}

func TestCustomerAndInvoiceRules(t *testing.T) {
	b, id := testBook(t)
	customer := b.Customers[0]

	if _, err := b.PutCustomer(Customer{Name: "verma auto parts"}); err == nil {
		t.Error("the same customer twice, differing only in case")
	}
	if _, err := b.PutCustomer(Customer{Name: "  "}); err == nil {
		t.Error("a customer with no name")
	}
	if _, err := b.PutCustomer(Customer{Name: "X", Mobile: "12345"}); err == nil {
		t.Error("a customer with a bad mobile number")
	}
	if _, err := b.PutCustomer(Customer{Name: "X", Channel: "fax"}); err == nil {
		t.Error("a customer on an unknown channel")
	}
	if err := b.RemoveCustomer(customer.ID); err == nil {
		t.Error("a customer with invoices was removed")
	}

	bad := []Invoice{
		{CustomerID: "nobody", Number: "1", DueOn: "2026-11-02", Amount: 100},
		{CustomerID: customer.ID, Number: "", DueOn: "2026-11-02", Amount: 100},
		{CustomerID: customer.ID, Number: "2", Amount: 100},
		{CustomerID: customer.ID, Number: "3", DueOn: "2026-11-02"},
		{CustomerID: customer.ID, Number: "4", IssuedOn: "2026-11-03", DueOn: "2026-11-02", Amount: 100},
		{CustomerID: customer.ID, Number: "ac/26-27/041", DueOn: "2026-11-02", Amount: 100}, // already on the book
	}
	for _, inv := range bad {
		if _, err := b.PutInvoice(inv); err == nil {
			t.Errorf("invoice %+v accepted", inv)
		}
	}

	// Correcting the header keeps the history; the amount cannot drop below what was received.
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-04", Amount: 10_000_00}, "2026-11-04"))
	edit := *b.invoice(id)
	edit.Events, edit.Amount = nil, 45_000_00
	_, err := b.PutInvoice(edit)
	must(t, err)
	if got := at(b, id, "2026-11-05"); got.Balance != 35_000_00 || len(b.invoice(id).Events) != 1 {
		t.Errorf("after correcting the amount: balance %d, %d entries", got.Balance, len(b.invoice(id).Events))
	}
	edit.Amount = 9_999_00
	if _, err := b.PutInvoice(edit); err == nil {
		t.Error("an invoice amount below what has already been received")
	}

	must(t, b.RemoveInvoice(id))
	must(t, b.RemoveCustomer(customer.ID))
	if err := b.RemoveInvoice(id); err == nil {
		t.Error("removing an invoice twice")
	}
}

func TestNormaliseRepairsAHandEditedFile(t *testing.T) {
	b := &Book{Invoices: []Invoice{{ID: "inv1"}}}
	must(t, b.Normalise())
	if len(b.Ladder) != 4 || b.Customers == nil || b.Invoices[0].Events == nil || b.Settings.Holidays == nil {
		t.Errorf("not repaired: %+v", b)
	}
	b.Ladder[0].WhatsApp = "{nonsense}"
	if err := b.Normalise(); err == nil {
		t.Error("a broken ladder in the data file should be reported, not sent")
	}
}

func TestImportInvoices(t *testing.T) {
	b, _ := testBook(t)
	sheet := "\xef\xbb\xbfCustomer, Invoice ,Issued,Due,Amount,Mobile,Contact\n" +
		"Kiran Fabricators,KF-101,01-10-2026,31-10-2026,\"1,18,000.00\",98450 12345,Kiran\n" + // new customer
		"Kiran Fabricators,KF-102,,2026-11-15,45000,,\n" + // same customer, second invoice
		"verma auto parts,AC/26-27/077,,2026-11-30,9000.5,,\n" + // existing customer, by name
		"Verma Auto Parts,AC/26-27/041,,2026-11-02,50000,,\n" + // already on the book
		"Nowhere Traders,NT-1,,31-02-2026,100,,\n" + // no such date
		"Bad Money Ltd,BM-1,,2026-11-30,12.345,,\n" + // three decimals
		",,,,,,\n"
	added, warnings, err := b.ImportInvoices(strings.NewReader(sheet))
	must(t, err)
	if added != 3 || len(warnings) != 3 {
		t.Fatalf("added %d, warnings %v", added, warnings)
	}
	for i, line := range []string{"line 5:", "line 6:", "line 7:"} {
		if !strings.HasPrefix(warnings[i], line) {
			t.Errorf("warning %d = %q, want it to name %s", i, warnings[i], line)
		}
	}
	if len(b.Customers) != 2 || len(b.Invoices) != 4 {
		t.Errorf("%d customers, %d invoices; a refused row must not leave a customer behind", len(b.Customers), len(b.Invoices))
	}
	kiran, _ := b.customerByName("Kiran Fabricators")
	if kiran.Mobile != "919845012345" || kiran.Contact != "Kiran" {
		t.Errorf("imported customer: %+v", kiran)
	}
	if inv := b.Invoices[1]; inv.Amount != 1_18_000_00 || inv.IssuedOn != "2026-10-01" || inv.DueOn != "2026-10-31" {
		t.Errorf("imported invoice: %+v", inv)
	}

	if _, _, err := b.ImportInvoices(strings.NewReader("customer,invoice,amount\nA,1,5\n")); err == nil {
		t.Error("a sheet with no due column was accepted")
	}
}

func TestLogAndQueueCSV(t *testing.T) {
	b, id := testBook(t)
	b.Settings.DLTEntityID, b.Settings.DLTHeader = "1101234567890", "ASHACS"
	send(t, b, id, "2026-11-03")
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-10", Note: "=HYPERLINK(\"x\")"}, "2026-11-05"))

	var log bytes.Buffer
	must(t, b.WriteLogCSV(&log))
	rows, err := csv.NewReader(&log).ReadAll()
	must(t, err)
	if len(rows) != 3 || rows[1][3] != "sent" || rows[1][4] != "Friendly reminder" || !strings.Contains(rows[1][11], "upi://pay") {
		t.Errorf("log rows: %q", rows)
	}
	if rows[2][8] != "50000.00" || rows[2][9] != "2026-11-10" || rows[2][10] != "'=HYPERLINK(\"x\")" {
		t.Errorf("promise row (and the formula guard): %q", rows[2])
	}

	// An SMS customer's due message, as a sheet for a provider.
	customer := b.Customers[0]
	customer.Channel = SMS
	_, err = b.PutCustomer(customer)
	must(t, err)
	b.Ladder[2].DLTTemplateID = "1107160000000012345"
	var queue bytes.Buffer
	must(t, b.WriteQueueCSV(&queue, "2026-11-12"))
	rows, err = csv.NewReader(&queue).ReadAll()
	must(t, err)
	if len(rows) != 2 {
		t.Fatalf("queue rows: %q", rows)
	}
	row := rows[1]
	if row[0] != "919876543210" || row[3] != "Firm reminder" || row[4] != "sms" || row[7] != "1101234567890" || row[8] != "ASHACS" || row[9] != "1107160000000012345" {
		t.Errorf("queue row: %q", row)
	}
	item := b.Queue("2026-11-12")[0]
	if item.SMS == nil || item.SMS.Parts != 1 || !strings.HasPrefix(item.SendURL, "sms:+919876543210?body=") {
		t.Errorf("SMS queue item: %+v", item)
	}
}
