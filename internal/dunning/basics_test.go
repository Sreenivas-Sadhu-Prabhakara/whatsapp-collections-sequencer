package dunning

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseDate(t *testing.T) {
	for raw, want := range map[string]Date{
		"2026-12-08":   "2026-12-08",
		" 2026-12-08 ": "2026-12-08",
		"08-12-2026":   "2026-12-08", // day first, as an Indian register writes it
		"08/12/2026":   "2026-12-08",
		"":             "",
	} {
		got, err := ParseDate(raw)
		if err != nil || got != want {
			t.Errorf("ParseDate(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"2026-02-30", "tomorrow", "2026-13-01", "8 Dec"} {
		if _, err := ParseDate(raw); err == nil {
			t.Errorf("ParseDate(%q) accepted a date that does not exist", raw)
		}
	}
}

func TestDateArithmetic(t *testing.T) {
	if got := Date("2026-12-30").AddDays(3); got != "2027-01-02" {
		t.Errorf("across the year end: %s", got)
	}
	if got := Date("2028-02-28").AddDays(1); got != "2028-02-29" {
		t.Errorf("leap day: %s", got)
	}
	if got := Date("2026-03-01").AddDays(-1); got != "2026-02-28" {
		t.Errorf("backwards: %s", got)
	}
	if got := Date("2026-12-12").DaysSince("2026-11-02"); got != 40 {
		t.Errorf("DaysSince = %d, want 40", got)
	}
	if got := Date("2026-12-05").Human(); got != "5 Dec 2026" {
		t.Errorf("Human = %q", got)
	}
}

func TestDateJSONIsValidatedAtTheBoundary(t *testing.T) {
	var in struct{ On Date }
	if err := json.Unmarshal([]byte(`{"On":"2026-02-31"}`), &in); err == nil {
		t.Error("a date that does not exist got through the decoder")
	}
	if err := json.Unmarshal([]byte(`{"On":"05-12-2026"}`), &in); err != nil || in.On != "2026-12-05" {
		t.Errorf("got %q, %v", in.On, err)
	}
}

func TestParseRupees(t *testing.T) {
	for raw, want := range map[string]Paise{
		"500":         500_00,
		"500.5":       500_50,
		"500.05":      500_05,
		"1,23,456.50": 123456_50,
		"₹ 1,000":     1000_00,
		"Rs. 250":     250_00,
		".75":         75,
		"0":           0,
	} {
		got, err := ParseRupees(raw)
		if err != nil || got != want {
			t.Errorf("ParseRupees(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "12.345", "-5", "1e3", "abc", "12.3.4", "1234567890123"} {
		if _, err := ParseRupees(raw); err == nil {
			t.Errorf("ParseRupees(%q) should be refused", raw)
		}
	}
}

func TestRupeeFormatting(t *testing.T) {
	for paise, want := range map[Paise]string{
		0:            "₹0",
		5:            "₹0.05",
		999_00:       "₹999",
		1000_00:      "₹1,000",
		99999_00:     "₹99,999",
		100000_00:    "₹1,00,000",
		12345678_50:  "₹1,23,45,678.50",
		1000000000_0: "₹10,00,00,000",
	} {
		if got := paise.Rupees(); got != want {
			t.Errorf("%d paise = %q, want %q", paise, got, want)
		}
	}
	if got := Paise(123456_50).SMSRupees(); got != "Rs.1,23,456.50" {
		t.Errorf("SMSRupees = %q", got)
	}
	if got := Paise(50000_00).Plain(); got != "50000.00" {
		t.Errorf("Plain = %q", got)
	}
	if got := Paise(7).Plain(); got != "0.07" {
		t.Errorf("Plain = %q", got)
	}
}

func TestNormaliseMobile(t *testing.T) {
	for _, raw := range []string{"9876543210", "98765 43210", "+91 98765-43210", "09876543210", "919876543210", "(+91) 9876543210"} {
		got, err := NormaliseMobile(raw)
		if err != nil || got != "919876543210" {
			t.Errorf("NormaliseMobile(%q) = %q, %v", raw, got, err)
		}
	}
	if got, err := NormaliseMobile(""); got != "" || err != nil {
		t.Errorf("empty should stay empty, got %q, %v", got, err)
	}
	for _, raw := range []string{"12345", "5876543210", "98765432101", "98765x3210", "022-2345-6789"} {
		if _, err := NormaliseMobile(raw); err == nil {
			t.Errorf("NormaliseMobile(%q) should be refused", raw)
		}
	}
}

func TestValidUPIID(t *testing.T) {
	for _, id := range []string{"asha@okhdfcbank", "asha.castings-1@ybl", "9876543210@upi"} {
		if err := ValidUPIID(id); err != nil {
			t.Errorf("%q refused: %v", id, err)
		}
	}
	for _, id := range []string{"", "asha", "asha@", "@ybl", "asha castings@ybl", "a@b", "asha@ok&am=1"} {
		if err := ValidUPIID(id); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
}

func TestUPILink(t *testing.T) {
	got := UPILink("asha@okhdfcbank", "Asha Castings & Co", 12345_50, "Invoice AC/041")
	want := "upi://pay?pa=asha@okhdfcbank&pn=Asha%20Castings%20%26%20Co&am=12345.50&cu=INR&tn=Invoice%20AC%2F041"
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	// No payee name, no amount, no note: still a valid link, nothing dangling.
	if got := UPILink("asha@ybl", "", 0, ""); got != "upi://pay?pa=asha@ybl&cu=INR" {
		t.Errorf("bare link = %s", got)
	}
	for _, merchantOnly := range []string{"&mc=", "&tr=", "&sign=", "&mode="} {
		if strings.Contains(got, merchantOnly) {
			t.Errorf("link carries the merchant-only parameter %s", merchantOnly)
		}
	}
}

func TestSendLinks(t *testing.T) {
	text := "Pay ₹500 & reply\nThanks"
	if got, want := WhatsAppLink("919876543210", text), "https://wa.me/919876543210?text=Pay%20%E2%82%B9500%20%26%20reply%0AThanks"; got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	if got, want := SMSLink("919876543210", "Pay Rs.500 now"), "sms:+919876543210?body=Pay%20Rs.500%20now"; got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	if WhatsAppLink("", text) != "" || SMSLink("", text) != "" {
		t.Error("no number must mean no link, not a link to nobody")
	}
}

func TestCountSMS(t *testing.T) {
	cases := []struct {
		text     string
		encoding string
		units    int
		parts    int
	}{
		{strings.Repeat("a", 160), "GSM-7", 160, 1},
		{strings.Repeat("a", 161), "GSM-7", 161, 2},
		{strings.Repeat("a", 306), "GSM-7", 306, 2},
		{strings.Repeat("a", 307), "GSM-7", 307, 3},
		{"[ok]", "GSM-7", 6, 1}, // each bracket is an escape pair
		{"Rs.500 due", "GSM-7", 10, 1},
		{"₹500 due", "UCS-2", 8, 1}, // the rupee sign is not in the GSM alphabet
		{strings.Repeat("क", 70), "UCS-2", 70, 1},
		{strings.Repeat("क", 71), "UCS-2", 71, 2},
		{"😀", "UCS-2", 2, 1}, // a surrogate pair is two units
	}
	for _, c := range cases {
		got := CountSMS(c.text)
		if got.Encoding != c.encoding || got.Units != c.units || got.Parts != c.parts {
			t.Errorf("CountSMS(%.12q…) = %+v, want %s %d units %d parts", c.text, got, c.encoding, c.units, c.parts)
		}
	}
}

func TestTemplateValidation(t *testing.T) {
	if err := ValidateTemplate("Hello {contact}, pay {amount}. {pay}"); err != nil {
		t.Errorf("a good template was refused: %v", err)
	}
	for _, bad := range []string{"", "   ", "Hello {name}", "Pay {amount} by {date}", "{#var#} due", strings.Repeat("x", maxTemplateLen+1)} {
		if err := ValidateTemplate(bad); err == nil {
			t.Errorf("template %.20q should be refused", bad)
		}
	}
}

func TestTemplateForms(t *testing.T) {
	template := "{business}: invoice {invoice} for {amount} is overdue. Pay {amount}. {pay}"
	if got, want := DLTForm(template), "{#var#}: invoice {#var#} for {#var#} is overdue. Pay {#var#}. {#var#}"; got != want {
		t.Errorf("DLTForm\n got %s\nwant %s", got, want)
	}
	form, order := WhatsAppForm(template)
	if want := "{{1}}: invoice {{2}} for {{3}} is overdue. Pay {{3}}. {{4}}"; form != want {
		t.Errorf("WhatsAppForm\n got %s\nwant %s", form, want)
	}
	if strings.Join(order, ",") != "business,invoice,amount,pay" {
		t.Errorf("variable key = %v", order)
	}
}

func TestDefaultLadderIsALadder(t *testing.T) {
	ladder := DefaultLadder()
	if err := validateLadder(ladder); err != nil {
		t.Fatalf("the shipped ladder does not pass its own rules: %v", err)
	}
	if ladder[0].Tone != Polite || ladder[len(ladder)-1].Tone != Final {
		t.Error("the shipped ladder should run polite to final")
	}
}

func TestLadderRules(t *testing.T) {
	change := func(edit func(steps []Step)) error {
		steps := DefaultLadder()
		edit(steps)
		return validateLadder(steps)
	}
	cases := map[string]func(steps []Step){
		"de-escalates":        func(s []Step) { s[3].Tone = Polite },
		"out of date order":   func(s []Step) { s[2].OffsetDays = 3 },
		"repeated key":        func(s []Step) { s[1].Key = s[0].Key },
		"unknown tone":        func(s []Step) { s[0].Tone = "angry" },
		"no name":             func(s []Step) { s[0].Name = "" },
		"unknown placeholder": func(s []Step) { s[0].WhatsApp = "Dear {buyer}" },
		"empty sms":           func(s []Step) { s[1].SMS = "" },
		"offset out of range": func(s []Step) { s[3].OffsetDays = 400 },
	}
	for name, edit := range cases {
		if err := change(edit); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := validateLadder(nil); err == nil {
		t.Error("an empty ladder was accepted")
	}
	// A reminder before the due date is allowed.
	if err := change(func(s []Step) { s[0].OffsetDays = -3 }); err != nil {
		t.Errorf("a pre-due step was refused: %v", err)
	}
}
