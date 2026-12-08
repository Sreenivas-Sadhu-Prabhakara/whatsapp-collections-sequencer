package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sreenivas-sadhu-prabhakara/whatsapp-collections-sequencer/internal/dunning"
)

const fixedToday = dunning.Date("2026-12-08")

func testServer(t *testing.T) *Server {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "book.json"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>x</title>")}}
	server := NewServer(store, fs.FS(ui))
	server.today = func() dunning.Date { return fixedToday } // every rule tested on a fixed day
	return server
}

// call makes one request from the tool's own page and returns the recorder.
func call(t *testing.T, server *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if raw, ok := body.(string); ok {
		reader = strings.NewReader(raw)
	} else if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode request: %v", err)
		}
		reader = strings.NewReader(string(encoded))
	} else {
		reader = strings.NewReader("")
	}
	request := httptest.NewRequest(method, target, reader)
	request.Host = "127.0.0.1:20210"
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

func decode[T any](t *testing.T, recorder *httptest.ResponseRecorder, want int) T {
	t.Helper()
	if recorder.Code != want {
		t.Fatalf("status %d, want %d: %s", recorder.Code, want, recorder.Body.String())
	}
	var out T
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode answer: %v (%s)", err, recorder.Body.String())
	}
	return out
}

func errorOf(t *testing.T, recorder *httptest.ResponseRecorder, want int) string {
	t.Helper()
	body := decode[map[string]string](t, recorder, want)
	if body["error"] == "" {
		t.Fatalf("a %d answer carried no error message", want)
	}
	return body["error"]
}

// A book of customers' mobile numbers and debts is not something another
// website may read or change.
func TestOtherOriginsAreTurnedAway(t *testing.T) {
	server := testServer(t)

	cases := []struct {
		name, method, host, fetchSite, origin string
		want                                  int
	}{
		{"a domain name could be rebound to this tool", "GET", "collections.example.com", "", "", http.StatusForbidden},
		{"localhost is fine", "GET", "localhost:20210", "", "", http.StatusOK},
		{"a bare IP is fine", "GET", "127.0.0.1:20210", "", "", http.StatusOK},
		{"a write from another site", "PUT", "127.0.0.1:20210", "cross-site", "", http.StatusForbidden},
		{"a write from another origin", "PUT", "127.0.0.1:20210", "", "http://evil.example", http.StatusForbidden},
		{"a write from the tool's own page", "PUT", "127.0.0.1:20210", "same-origin", "http://127.0.0.1:20210", http.StatusOK},
	}
	for _, c := range cases {
		target, body := "/api/state", ""
		if c.method == "PUT" {
			target, body = "/api/customer", `{"name":"Sample Traders"}`
		}
		request := httptest.NewRequest(c.method, target, strings.NewReader(body))
		request.Host = c.host
		if c.fetchSite != "" {
			request.Header.Set("Sec-Fetch-Site", c.fetchSite)
		}
		if c.origin != "" {
			request.Header.Set("Origin", c.origin)
		}
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != c.want {
			t.Errorf("%s: status %d, want %d (%s)", c.name, recorder.Code, c.want, recorder.Body.String())
		}
	}
}

func TestStateOfAnEmptyBook(t *testing.T) {
	server := testServer(t)
	state := decode[stateResponse](t, call(t, server, "GET", "/api/state", nil), http.StatusOK)
	if state.Today != fixedToday || state.AsOf != fixedToday {
		t.Errorf("today %q, as-of %q", state.Today, state.AsOf)
	}
	if len(state.Ladder) == 0 || len(state.Placeholders) == 0 || len(state.Defaults.Ladder) == 0 {
		t.Error("an empty book did not come back with a ladder, placeholders and defaults")
	}
	if state.Queue == nil || state.Invoices == nil {
		t.Error("the queue and the invoice list must be empty lists, not null, or the page cannot draw them")
	}
}

// The whole working day, through the API the interface actually uses.
func TestADayOfCollecting(t *testing.T) {
	server := testServer(t)

	settings := call(t, server, "PUT", "/api/settings", map[string]any{
		"business": "Nandi Industrial Supplies", "upiId": "nandisupplies@okicici",
		"bankDetails": "A/c 123456789012, IFSC ICIC0001234", "upiLimit": "1,00,000",
		"minGapDays": 3, "promiseGraceDays": 1, "escalateOnBrokenPromise": true,
		"noSendWeekdays": []int{}, "holidays": []string{}, "dltHeader": "NANDIS",
	})
	state := decode[stateResponse](t, settings, http.StatusOK)
	if state.Settings.UPILimit != 1_00_000_00 {
		t.Fatalf("the UPI limit came back as %d paise", state.Settings.UPILimit)
	}

	state = decode[stateResponse](t, call(t, server, "PUT", "/api/customer",
		map[string]any{"name": "Sample Traders", "contact": "Ramesh", "mobile": "+91 98765 43210"}), http.StatusOK)
	customerID := state.Customers[0].ID
	if state.Customers[0].Mobile != "919876543210" || state.Customers[0].Channel != dunning.WhatsApp {
		t.Fatalf("customer came back as %+v", state.Customers[0])
	}

	state = decode[stateResponse](t, call(t, server, "PUT", "/api/invoice", map[string]any{
		"customerId": customerID, "number": "INV-0042", "issuedOn": "01-10-2026",
		"dueOn": "2026-11-28", "amount": "₹48,500.50",
	}), http.StatusOK)
	if len(state.Invoices) != 1 || state.Invoices[0].Amount != 48_500_50 {
		t.Fatalf("invoice came back as %+v", state.Invoices)
	}
	invoiceID := state.Invoices[0].ID

	// Ten days past due, so the first step is owed and the message carries a
	// UPI link for the exact balance.
	if len(state.Queue) != 1 {
		t.Fatalf("queue has %d items, want the one overdue invoice", len(state.Queue))
	}
	item := state.Queue[0]
	for _, want := range []string{"Ramesh", "INV-0042", "₹48,500.50", "upi://pay?pa=nandisupplies@okicici", "am=48500.50"} {
		if !strings.Contains(item.Text, want) {
			t.Errorf("the message does not contain %q:\n%s", want, item.Text)
		}
	}
	if !strings.HasPrefix(item.SendURL, "https://wa.me/919876543210?text=") {
		t.Errorf("send URL is %q", item.SendURL)
	}
	if len(item.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", item.Warnings)
	}

	// Sending it moves the ladder on and keeps what was said.
	state = decode[stateResponse](t, call(t, server, "POST", "/api/event", map[string]any{
		"invoiceId": invoiceID, "kind": "sent", "stepKey": item.Step.Key,
	}), http.StatusOK)
	if len(state.Queue) != 0 {
		t.Error("the same message is still due after being marked sent")
	}
	if n := state.Invoices[0].State.StepsSent; n != 1 {
		t.Errorf("steps sent %d, want 1", n)
	}
	if got := state.Invoices[0].Events[0].Text; got != item.Text {
		t.Errorf("the record does not hold the exact text that went out:\n%s", got)
	}

	// A promise stops the ladder; the status says so.
	state = decode[stateResponse](t, call(t, server, "POST", "/api/event", map[string]any{
		"invoiceId": invoiceID, "kind": "promise", "promiseOn": "2026-12-20", "note": "Ramesh on the phone",
	}), http.StatusOK)
	if state.Invoices[0].State.Status != dunning.StatusPromised {
		t.Errorf("status after a promise is %q", state.Invoices[0].State.Status)
	}
	if state.Summary.Promised != 48_500_50 {
		t.Errorf("promised money is %d paise", state.Summary.Promised)
	}

	// Part payment leaves the rest to collect.
	state = decode[stateResponse](t, call(t, server, "POST", "/api/event", map[string]any{
		"invoiceId": invoiceID, "kind": "payment", "amount": "20000", "on": "2026-12-08",
	}), http.StatusOK)
	if got := state.Invoices[0].State.Balance; got != 28_500_50 {
		t.Errorf("balance after part payment is %d paise", got)
	}

	// Undo takes the payment back off.
	state = decode[stateResponse](t, call(t, server, "POST", "/api/undo?id="+invoiceID, nil), http.StatusOK)
	if got := state.Invoices[0].State.Balance; got != 48_500_50 {
		t.Errorf("balance after undo is %d paise", got)
	}

	// The log holds the text; the day's CSV carries the DLT header.
	log := call(t, server, "GET", "/api/log.csv", nil)
	if log.Code != http.StatusOK || !strings.Contains(log.Body.String(), "INV-0042") {
		t.Errorf("log CSV: %d %q", log.Code, log.Body.String())
	}
	queue := call(t, server, "GET", "/api/queue.csv?asOf=2027-01-15", nil)
	if queue.Code != http.StatusOK || !strings.Contains(queue.Body.String(), "NANDIS") {
		t.Errorf("queue CSV: %d %q", queue.Code, queue.Body.String())
	}
}

// Looking ahead must not be able to change anything, and must answer for the
// day asked about.
func TestAsOfLooksAheadWithoutRecordingAnything(t *testing.T) {
	server := testServer(t)
	state := decode[stateResponse](t, call(t, server, "PUT", "/api/customer",
		map[string]any{"name": "Kaveri Motors", "mobile": "9876500000"}), http.StatusOK)
	state = decode[stateResponse](t, call(t, server, "PUT", "/api/invoice", map[string]any{
		"customerId": state.Customers[0].ID, "number": "INV-1", "dueOn": "2026-12-20", "amount": "5000",
	}), http.StatusOK)
	if state.Invoices[0].State.Status != dunning.StatusNotDue {
		t.Fatalf("an invoice due in twelve days is %q today", state.Invoices[0].State.Status)
	}

	ahead := decode[stateResponse](t, call(t, server, "GET", "/api/state?asOf=2026-12-22", nil), http.StatusOK)
	if ahead.AsOf != "2026-12-22" || ahead.Today != fixedToday {
		t.Errorf("as-of %q, today %q", ahead.AsOf, ahead.Today)
	}
	if len(ahead.Queue) != 1 {
		t.Errorf("looking ahead to the 22nd shows %d messages, want 1", len(ahead.Queue))
	}

	if got := errorOf(t, call(t, server, "GET", "/api/state?asOf=nonsense", nil), http.StatusBadRequest); got == "" {
		t.Error("a nonsense as-of date was accepted")
	}
}

func TestPreviewUsesTheOwnersRealPayDetails(t *testing.T) {
	server := testServer(t)
	call(t, server, "PUT", "/api/settings", map[string]any{
		"business": "Nandi Industrial Supplies", "upiId": "nandisupplies@okicici",
		"upiLimit": "100000", "minGapDays": 3, "promiseGraceDays": 1,
		"noSendWeekdays": []int{}, "holidays": []string{},
	})
	step := dunning.DefaultLadder()[2]
	preview := decode[dunning.Preview](t, call(t, server, "POST", "/api/preview",
		map[string]any{"step": step}), http.StatusOK)
	if !strings.Contains(preview.WhatsApp, "nandisupplies@okicici") {
		t.Errorf("the preview does not show the real UPI ID:\n%s", preview.WhatsApp)
	}
	if strings.Contains(preview.SMS, "://") {
		t.Errorf("the SMS preview carries a link:\n%s", preview.SMS)
	}
	if !strings.Contains(preview.WhatsAppForm, "{{1}}") || !strings.Contains(preview.DLTForm, "{#var#}") {
		t.Errorf("registration forms are wrong: %q / %q", preview.WhatsAppForm, preview.DLTForm)
	}
	if preview.SMSCount.Parts < 1 {
		t.Error("the SMS part count was not worked out")
	}

	// A placeholder the tool cannot fill is refused here, not sent out blank.
	step.WhatsApp = "Hello {contct}, pay up"
	errorOf(t, call(t, server, "POST", "/api/preview", map[string]any{"step": step}), http.StatusBadRequest)
}

func TestImportReportsTheBadRowsAndKeepsTheGoodOnes(t *testing.T) {
	server := testServer(t)
	body := strings.Join([]string{
		"customer,invoice,issued,due,amount,mobile",
		"Sample Traders,INV-0042,2026-10-01,2026-10-31,48500,98765 43210",
		"Kaveri Motors,INV-0043,2026-11-20,03-12-2026,\"1,12,000.50\",9876500000",
		"Broken Row,INV-0044,2026-11-20,not-a-date,999,9876500001",
	}, "\n")
	result := decode[importResponse](t, call(t, server, "POST", "/api/invoices.csv", body), http.StatusOK)
	if result.Added != 2 || len(result.Warnings) != 1 {
		t.Fatalf("added %d, warnings %v", result.Added, result.Warnings)
	}
	if !strings.Contains(result.Warnings[0], "line 4") {
		t.Errorf("the warning does not name the line: %q", result.Warnings[0])
	}
	state := decode[stateResponse](t, call(t, server, "GET", "/api/state", nil), http.StatusOK)
	if len(state.Invoices) != 2 || len(state.Customers) != 2 {
		t.Errorf("after the import: %d invoices, %d customers", len(state.Invoices), len(state.Customers))
	}
	// The row that failed must not have left its customer behind.
	for _, customer := range state.Customers {
		if customer.Name == "Broken Row" {
			t.Error("a refused row left its customer on the book")
		}
	}

	// A file with no usable header is one error, not a hundred warnings.
	errorOf(t, call(t, server, "POST", "/api/invoices.csv", "name,amount\nx,1"), http.StatusBadRequest)
}

func TestRefusalsComeBackAsPlainMessages(t *testing.T) {
	server := testServer(t)
	state := decode[stateResponse](t, call(t, server, "PUT", "/api/customer",
		map[string]any{"name": "Sample Traders", "mobile": "9876543210"}), http.StatusOK)
	customerID := state.Customers[0].ID

	for _, c := range []struct {
		name, method, target string
		body                 any
	}{
		{"a customer with no name", "PUT", "/api/customer", map[string]any{"name": "   "}},
		{"a number that is not an Indian mobile", "PUT", "/api/customer", map[string]any{"name": "X", "mobile": "12345"}},
		{"a UPI ID that cannot be one", "PUT", "/api/settings", map[string]any{"upiId": "not-a-upi-id"}},
		{"an amount that is not money", "PUT", "/api/invoice", map[string]any{"customerId": customerID, "number": "I1", "dueOn": "2026-11-01", "amount": "lots"}},
		{"an invoice with no due date", "PUT", "/api/invoice", map[string]any{"customerId": customerID, "number": "I1", "amount": "100"}},
		{"a ladder that de-escalates", "PUT", "/api/ladder", map[string]any{"steps": []map[string]any{
			{"key": "a", "name": "A", "tone": "final", "offsetDays": 1, "whatsapp": "x", "sms": "x"},
			{"key": "b", "name": "B", "tone": "polite", "offsetDays": 2, "whatsapp": "x", "sms": "x"},
		}}},
		{"an empty ladder", "PUT", "/api/ladder", map[string]any{"steps": []map[string]any{}}},
		{"an entry on an invoice that is not there", "POST", "/api/event", map[string]any{"invoiceId": "nope", "kind": "note", "note": "hello"}},
		{"a field the tool does not know", "PUT", "/api/customer", `{"name":"X","surprise":true}`},
		{"a customer who is not on the book", "DELETE", "/api/customer?id=nope", nil},
	} {
		if got := errorOf(t, call(t, server, c.method, c.target, c.body), http.StatusBadRequest); got == "" {
			t.Errorf("%s: no message", c.name)
		}
	}

	// A customer with invoices cannot be deleted out from under their history.
	decode[stateResponse](t, call(t, server, "PUT", "/api/invoice", map[string]any{
		"customerId": customerID, "number": "INV-1", "dueOn": "2026-11-01", "amount": "100",
	}), http.StatusOK)
	errorOf(t, call(t, server, "DELETE", "/api/customer?id="+customerID, nil), http.StatusBadRequest)
}

func TestTheInterfaceIsServedFromTheBinary(t *testing.T) {
	server := testServer(t)
	page := call(t, server, "GET", "/", nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "<title>") {
		t.Fatalf("the page was not served: %d %q", page.Code, page.Body.String())
	}
	if got := page.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options is %q", got)
	}
	if got := page.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control is %q", got)
	}
}
