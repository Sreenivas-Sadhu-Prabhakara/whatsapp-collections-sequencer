package dunning

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Tone is how hard a step pushes. A ladder only ever climbs: polite, then
// firm, then final.
type Tone string

const (
	Polite Tone = "polite"
	Firm   Tone = "firm"
	Final  Tone = "final"
)

func (t Tone) rank() int {
	switch t {
	case Polite:
		return 1
	case Firm:
		return 2
	case Final:
		return 3
	}
	return 0
}

// Channel is where a message goes.
type Channel string

const (
	WhatsApp Channel = "whatsapp"
	SMS      Channel = "sms"
)

// Step is one rung of the dunning ladder: when it falls due, counted in days
// from the invoice's due date, and what it says on each channel.
type Step struct {
	Key        string `json:"key"` // stable identity; sent messages refer to it
	Name       string `json:"name"`
	Tone       Tone   `json:"tone"`
	OffsetDays int    `json:"offsetDays"` // days after the due date; negative is before it
	WhatsApp   string `json:"whatsapp"`
	SMS        string `json:"sms"`
	// DLTTemplateID is the content template ID your telecom operator's DLT
	// portal gave you for the SMS wording, if you registered it.
	DLTTemplateID string `json:"dltTemplateId"`
}

// Placeholder is a {name} a template may use.
type Placeholder struct {
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}

var placeholders = []Placeholder{
	{"customer", "the customer's business name"},
	{"contact", "the person you deal with there; the customer name if none is recorded"},
	{"business", "your own business name"},
	{"invoice", "the invoice number"},
	{"amount", "what is still unpaid on the invoice"},
	{"invoice_amount", "the invoice's full value"},
	{"due_date", "the due date, as 5 Dec 2026"},
	{"overdue", "how far past due, as \"12 days\""},
	{"pay", "how to pay: your UPI ID, a UPI pay link for the exact balance on WhatsApp, and your bank details"},
}

// Placeholders lists what a template may use, for the editor.
func Placeholders() []Placeholder { return append([]Placeholder(nil), placeholders...) }

var tokenPattern = regexp.MustCompile(`\{([^{}\s]*)\}`)

func knownPlaceholder(name string) bool {
	for _, p := range placeholders {
		if p.Name == name {
			return true
		}
	}
	return false
}

const maxTemplateLen = 2000

// ValidateTemplate refuses wording that is empty or uses a {placeholder} the
// tool would send out unfilled.
func ValidateTemplate(template string) error {
	if strings.TrimSpace(template) == "" {
		return fmt.Errorf("the wording is empty")
	}
	if len(template) > maxTemplateLen {
		return fmt.Errorf("the wording is longer than %d characters", maxTemplateLen)
	}
	for _, match := range tokenPattern.FindAllStringSubmatch(template, -1) {
		if !knownPlaceholder(match[1]) {
			return fmt.Errorf("%s is not a placeholder this tool fills in", match[0])
		}
	}
	return nil
}

// fill replaces every known {placeholder} with its value.
func fill(template string, values map[string]string) string {
	return tokenPattern.ReplaceAllStringFunc(template, func(token string) string {
		if value, ok := values[token[1:len(token)-1]]; ok {
			return value
		}
		return token
	})
}

// DLTForm is the wording as a DLT content template is registered: every
// variable part written {#var#}.
func DLTForm(template string) string {
	return tokenPattern.ReplaceAllStringFunc(template, func(token string) string {
		if knownPlaceholder(token[1 : len(token)-1]) {
			return "{#var#}"
		}
		return token
	})
}

// WhatsAppForm is the wording as a WhatsApp Business message template is
// submitted: variables numbered {{1}}, {{2}} in order of first use. It also
// returns which placeholder each number stands for.
func WhatsAppForm(template string) (string, []string) {
	var order []string
	form := tokenPattern.ReplaceAllStringFunc(template, func(token string) string {
		name := token[1 : len(token)-1]
		if !knownPlaceholder(name) {
			return token
		}
		for i, seen := range order {
			if seen == name {
				return "{{" + strconv.Itoa(i+1) + "}}"
			}
		}
		order = append(order, name)
		return "{{" + strconv.Itoa(len(order)) + "}}"
	})
	return form, order
}

const maxSteps = 12

// validateLadder checks the rules that make a list of steps a ladder: it is
// ordered in time and it never de-escalates.
func validateLadder(steps []Step) error {
	if len(steps) == 0 {
		return fmt.Errorf("a ladder needs at least one step")
	}
	if len(steps) > maxSteps {
		return fmt.Errorf("a ladder of more than %d steps is not escalation, it is noise", maxSteps)
	}
	seen := map[string]bool{}
	for i, step := range steps {
		label := fmt.Sprintf("step %d", i+1)
		if step.Name != "" {
			label = fmt.Sprintf("step %d (%s)", i+1, step.Name)
		}
		if step.Name == "" {
			return fmt.Errorf("%s needs a name", label)
		}
		if step.Key == "" || seen[step.Key] {
			return fmt.Errorf("%s has a missing or repeated key", label)
		}
		seen[step.Key] = true
		if step.Tone.rank() == 0 {
			return fmt.Errorf("%s: tone %q is not polite, firm or final", label, step.Tone)
		}
		if step.OffsetDays < -30 || step.OffsetDays > 365 {
			return fmt.Errorf("%s: %d days from the due date is outside -30 to 365", label, step.OffsetDays)
		}
		if i > 0 {
			if step.OffsetDays < steps[i-1].OffsetDays {
				return fmt.Errorf("%s falls due before the step above it; steps must be in date order", label)
			}
			if step.Tone.rank() < steps[i-1].Tone.rank() {
				return fmt.Errorf("%s is %s after a %s step; a ladder only climbs, polite to firm to final", label, step.Tone, steps[i-1].Tone)
			}
		}
		if err := ValidateTemplate(step.WhatsApp); err != nil {
			return fmt.Errorf("%s, WhatsApp wording: %w", label, err)
		}
		if err := ValidateTemplate(step.SMS); err != nil {
			return fmt.Errorf("%s, SMS wording: %w", label, err)
		}
	}
	return nil
}

// DefaultLadder is the ladder a new book starts with. The days and the wording
// are this tool's own convention, not anybody's rule: four messages over a
// month, each firmer than the last. Edit all of it.
func DefaultLadder() []Step {
	return []Step{
		{
			Key: "friendly", Name: "Friendly reminder", Tone: Polite, OffsetDays: 1,
			WhatsApp: "Hello {contact}, a gentle reminder from {business}: invoice {invoice} for {invoice_amount} was due on {due_date}, and {amount} is showing as unpaid. If it has already been paid, please ignore this and share the payment reference.\n\n{pay}\n\nThank you.",
			SMS:      "{business}: reminder - invoice {invoice} for {amount} was due on {due_date}. {pay}. Please ignore if paid.",
		},
		{
			Key: "follow-up", Name: "Second reminder", Tone: Polite, OffsetDays: 7,
			WhatsApp: "Hello {contact}, following up on invoice {invoice} from {business}: {amount} is now {overdue} past its due date of {due_date}. Could you tell us the date we can expect payment? We will note it against the invoice.\n\n{pay}",
			SMS:      "{business}: invoice {invoice} for {amount} is {overdue} overdue. Please share a payment date. {pay}",
		},
		{
			Key: "firm", Name: "Firm reminder", Tone: Firm, OffsetDays: 15,
			WhatsApp: "{contact}, invoice {invoice} from {business} is still unpaid: {amount}, {overdue} overdue (due {due_date}). Please arrange payment this week, or reply with a firm payment date.\n\n{pay}",
			SMS:      "{business}: invoice {invoice} for {amount} is {overdue} overdue. Please pay this week or confirm a date. {pay}",
		},
		{
			Key: "final", Name: "Final notice", Tone: Final, OffsetDays: 30,
			WhatsApp: "{contact}, this is our final reminder for invoice {invoice}: {amount}, {overdue} overdue (due {due_date}). If we do not receive payment or a confirmed payment date within 7 days, we will have to take this up formally and review further supplies on credit.\n\n{pay}\n\n{business}",
			SMS:      "{business}: FINAL reminder - invoice {invoice} for {amount}, {overdue} overdue. Pay or confirm a date within 7 days. {pay}",
		},
	}
}

// Preview is one step's wording filled in for a made-up invoice, and the forms
// it would be registered in.
type Preview struct {
	WhatsApp     string   `json:"whatsapp"`
	WhatsAppForm string   `json:"whatsappForm"` // {{1}}, {{2}} … as a WhatsApp Business template
	WhatsAppVars []string `json:"whatsappVars"` // which placeholder each number stands for
	SMS          string   `json:"sms"`
	SMSCount     SMSCount `json:"smsCount"`
	DLTForm      string   `json:"dltForm"` // {#var#} as a DLT content template
	Warnings     []string `json:"warnings"`
}

// Preview fills a step in for a sample customer — ₹48,500, twelve days overdue
// — using the owner's real settings, so the pay details shown are the ones
// that would go out.
func (b *Book) Preview(step Step, today Date) (Preview, error) {
	if err := ValidateTemplate(step.WhatsApp); err != nil {
		return Preview{}, fmt.Errorf("WhatsApp wording: %w", err)
	}
	if err := ValidateTemplate(step.SMS); err != nil {
		return Preview{}, fmt.Errorf("SMS wording: %w", err)
	}
	sample := &Book{Settings: b.Settings, Ladder: []Step{step},
		Customers: []Customer{{ID: "c", Name: "Sample Traders", Contact: "Ramesh", Mobile: "919876543210"}}}
	inv := Invoice{ID: "i", CustomerID: "c", Number: "INV-0042", DueOn: today.AddDays(-12), Amount: 48_500_00}

	var out Preview
	var smsWarnings []string
	out.WhatsApp, out.Warnings = sample.Render(inv, step, WhatsApp, today)
	out.SMS, smsWarnings = sample.Render(inv, step, SMS, today)
	for _, warning := range smsWarnings {
		if !slices.Contains(out.Warnings, warning) {
			out.Warnings = append(out.Warnings, warning)
		}
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	out.SMSCount = CountSMS(out.SMS)
	out.WhatsAppForm, out.WhatsAppVars = WhatsAppForm(step.WhatsApp)
	out.DLTForm = DLTForm(step.SMS)
	return out, nil
}
