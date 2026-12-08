package dunning

import (
	"fmt"
	"slices"
	"strings"
)

// Settings are the owner's own figures. None of them is a rule of anybody
// else's: the defaults are conventions and every one is editable.
type Settings struct {
	Business    string `json:"business"`
	UPIID       string `json:"upiId"`
	PayeeName   string `json:"payeeName"` // the name the UPI ID is registered in, if not the business name
	BankDetails string `json:"bankDetails"`
	// UPILimit is the most one UPI payment can carry. Above it the pay link is
	// left out, because the payer's app would refuse it. Limits differ by
	// bank and by kind of payment and they change: check current rules. Zero
	// turns the check off.
	UPILimit Paise `json:"upiLimitPaise"`
	// MinGapDays is the least quiet between two messages on one invoice, and
	// after any payment on it.
	MinGapDays int `json:"minGapDays"`
	// PromiseGraceDays is how long past a promised date the ladder still waits.
	PromiseGraceDays int `json:"promiseGraceDays"`
	// EscalateOnBrokenPromise skips any remaining polite steps once a promise
	// has been missed.
	EscalateOnBrokenPromise bool `json:"escalateOnBrokenPromise"`
	// NoSendWeekdays are days nothing is scheduled on: 0 Sunday … 6 Saturday.
	NoSendWeekdays []int  `json:"noSendWeekdays"`
	Holidays       []Date `json:"holidays"`
	// DLT identifiers from your telecom operator's portal, carried into the
	// day's export for an SMS provider. The tool never checks them.
	DLTEntityID string `json:"dltEntityId"`
	DLTHeader   string `json:"dltHeader"`
}

// DefaultUPILimit is ₹1,00,000, the long-standing general ceiling on one UPI
// payment. Indicative only: several categories carry higher limits and banks
// set their own lower ones. Editable in the tool; labelled "check current rules".
const DefaultUPILimit Paise = 1_00_000_00

// DefaultSettings are the conventions a new book starts with.
func DefaultSettings() Settings {
	return Settings{
		UPILimit:                DefaultUPILimit,
		MinGapDays:              3,
		PromiseGraceDays:        1,
		EscalateOnBrokenPromise: true,
		NoSendWeekdays:          []int{0},
		Holidays:                []Date{},
	}
}

func (s *Settings) validate() error {
	s.Business = oneLine(s.Business)
	s.UPIID = strings.TrimSpace(s.UPIID)
	s.PayeeName = oneLine(s.PayeeName)
	s.BankDetails = oneLine(s.BankDetails)
	s.DLTEntityID = oneLine(s.DLTEntityID)
	s.DLTHeader = oneLine(s.DLTHeader)
	if s.UPIID != "" {
		if err := ValidUPIID(s.UPIID); err != nil {
			return err
		}
	}
	if s.UPILimit < 0 {
		return fmt.Errorf("the UPI limit cannot be negative; use 0 to turn the check off")
	}
	if s.MinGapDays < 0 || s.MinGapDays > 60 {
		return fmt.Errorf("the gap between messages must be 0 to 60 days")
	}
	if s.PromiseGraceDays < 0 || s.PromiseGraceDays > 30 {
		return fmt.Errorf("the grace on a promise must be 0 to 30 days")
	}
	for _, day := range s.NoSendWeekdays {
		if day < 0 || day > 6 {
			return fmt.Errorf("weekday %d is not 0 (Sunday) to 6 (Saturday)", day)
		}
	}
	slices.Sort(s.NoSendWeekdays)
	s.NoSendWeekdays = slices.Compact(s.NoSendWeekdays)
	if len(s.NoSendWeekdays) > 6 {
		return fmt.Errorf("at least one day of the week has to be a sending day")
	}
	if s.NoSendWeekdays == nil {
		s.NoSendWeekdays = []int{}
	}
	s.Holidays = slices.DeleteFunc(s.Holidays, func(d Date) bool { return d == "" })
	slices.Sort(s.Holidays)
	s.Holidays = slices.Compact(s.Holidays)
	if len(s.Holidays) > 366 {
		return fmt.Errorf("more than 366 holidays")
	}
	if s.Holidays == nil {
		s.Holidays = []Date{}
	}
	return nil
}

// nextSendDay rolls a date forward off the owner's no-send weekdays and
// holidays. validate guarantees a sending weekday exists and caps the holiday
// list, so the loop ends.
func (s Settings) nextSendDay(d Date) Date {
	for slices.Contains(s.NoSendWeekdays, int(d.time().Weekday())) || slices.Contains(s.Holidays, d) {
		d = d.AddDays(1)
	}
	return d
}

// oneLine trims and flattens whitespace: these fields go into messages.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// Customer is a buyer who is sent reminders.
type Customer struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Contact string  `json:"contact"` // the person in accounts you actually message
	Mobile  string  `json:"mobile"`  // 91XXXXXXXXXX, or empty until known
	Channel Channel `json:"channel"`
	// DoNotContact is the customer's own request not to be messaged. Nothing
	// is scheduled for them while it is set.
	DoNotContact bool   `json:"doNotContact"`
	Notes        string `json:"notes"`
}

// EventKind is what happened on an invoice.
type EventKind string

const (
	EventSent    EventKind = "sent"
	EventPayment EventKind = "payment"
	EventPromise EventKind = "promise"
	EventHold    EventKind = "hold"
	EventRelease EventKind = "release"
	EventNote    EventKind = "note"
)

// Event is one dated entry in an invoice's history. The history is the record
// of what was said: a sent message keeps the exact text that went out.
type Event struct {
	On   Date      `json:"on"`
	Kind EventKind `json:"kind"`

	// sent
	StepKey  string  `json:"stepKey,omitempty"`
	StepName string  `json:"stepName,omitempty"`
	Tone     Tone    `json:"tone,omitempty"`
	Channel  Channel `json:"channel,omitempty"`
	To       string  `json:"to,omitempty"`
	Text     string  `json:"text,omitempty"`

	// payment: what was received. promise: what was promised. sent: the
	// balance the message asked for.
	Amount Paise `json:"amountPaise,omitempty"`
	// promise: the date the customer said they would pay by.
	PromiseOn Date `json:"promiseOn,omitempty"`

	Note string `json:"note,omitempty"`
}

// Invoice is one bill being collected, with everything that has happened on it.
type Invoice struct {
	ID         string  `json:"id"`
	CustomerID string  `json:"customerId"`
	Number     string  `json:"number"`
	IssuedOn   Date    `json:"issuedOn"`
	DueOn      Date    `json:"dueOn"`
	Amount     Paise   `json:"amountPaise"`
	Events     []Event `json:"events"`
}

// Book is everything in the data file.
type Book struct {
	Settings  Settings   `json:"settings"`
	Ladder    []Step     `json:"ladder"`
	Customers []Customer `json:"customers"`
	Invoices  []Invoice  `json:"invoices"`
	Seq       int        `json:"seq"` // last number handed out for an ID
}

// New is an empty book with the default ladder and settings.
func New() *Book {
	return &Book{Settings: DefaultSettings(), Ladder: DefaultLadder(), Customers: []Customer{}, Invoices: []Invoice{}}
}

// Normalise repairs what a hand-edited data file may have left out, so the
// rest of the package can rely on non-nil lists and a usable ladder.
func (b *Book) Normalise() error {
	if err := b.Settings.validate(); err != nil {
		return err
	}
	if len(b.Ladder) == 0 {
		b.Ladder = DefaultLadder()
	}
	if err := validateLadder(b.Ladder); err != nil {
		return err
	}
	if b.Customers == nil {
		b.Customers = []Customer{}
	}
	if b.Invoices == nil {
		b.Invoices = []Invoice{}
	}
	for i := range b.Invoices {
		if b.Invoices[i].Events == nil {
			b.Invoices[i].Events = []Event{}
		}
	}
	return nil
}

func (b *Book) nextID(prefix string) string {
	b.Seq++
	return fmt.Sprintf("%s%d", prefix, b.Seq)
}

// SetSettings replaces the settings after checking them.
func (b *Book) SetSettings(s Settings) error {
	if err := s.validate(); err != nil {
		return err
	}
	b.Settings = s
	return nil
}

// SetLadder replaces the ladder. A step with no key is new and is given one;
// a step that keeps its key keeps its history, so rewording a step does not
// make invoices forget that they were already sent it.
func (b *Book) SetLadder(steps []Step) error {
	steps = slices.Clone(steps)
	seq := b.Seq
	for i := range steps {
		steps[i].Name = oneLine(steps[i].Name)
		steps[i].Key = strings.TrimSpace(steps[i].Key)
		steps[i].WhatsApp = strings.TrimSpace(steps[i].WhatsApp)
		steps[i].SMS = strings.TrimSpace(steps[i].SMS)
		steps[i].DLTTemplateID = oneLine(steps[i].DLTTemplateID)
		if steps[i].Key == "" {
			seq++
			steps[i].Key = fmt.Sprintf("step%d", seq)
		}
	}
	if err := validateLadder(steps); err != nil {
		return err
	}
	b.Ladder, b.Seq = steps, seq
	return nil
}

// Customer finds a customer by ID.
func (b *Book) Customer(id string) (Customer, bool) {
	for _, c := range b.Customers {
		if c.ID == id {
			return c, true
		}
	}
	return Customer{}, false
}

func (b *Book) customerByName(name string) (Customer, bool) {
	for _, c := range b.Customers {
		if strings.EqualFold(c.Name, name) {
			return c, true
		}
	}
	return Customer{}, false
}

// PutCustomer adds a customer, or updates the one with the same ID.
func (b *Book) PutCustomer(in Customer) (Customer, error) {
	in.Name = oneLine(in.Name)
	in.Contact = oneLine(in.Contact)
	in.Notes = oneLine(in.Notes)
	if in.Name == "" {
		return Customer{}, fmt.Errorf("a customer needs a name")
	}
	mobile, err := NormaliseMobile(in.Mobile)
	if err != nil {
		return Customer{}, err
	}
	in.Mobile = mobile
	switch in.Channel {
	case "":
		in.Channel = WhatsApp
	case WhatsApp, SMS:
	default:
		return Customer{}, fmt.Errorf("channel %q is not whatsapp or sms", in.Channel)
	}
	if other, found := b.customerByName(in.Name); found && other.ID != in.ID {
		return Customer{}, fmt.Errorf("%s is already on the book", other.Name)
	}
	if in.ID == "" {
		in.ID = b.nextID("c")
		b.Customers = append(b.Customers, in)
		return in, nil
	}
	for i := range b.Customers {
		if b.Customers[i].ID == in.ID {
			b.Customers[i] = in
			return in, nil
		}
	}
	return Customer{}, fmt.Errorf("no customer %q on the book", in.ID)
}

// RemoveCustomer deletes a customer who has no invoices. One with invoices is
// refused: deleting them would orphan a history of what was said.
func (b *Book) RemoveCustomer(id string) error {
	for _, inv := range b.Invoices {
		if inv.CustomerID == id {
			return fmt.Errorf("this customer still has invoices on the book; remove those first")
		}
	}
	before := len(b.Customers)
	b.Customers = slices.DeleteFunc(b.Customers, func(c Customer) bool { return c.ID == id })
	if len(b.Customers) == before {
		return fmt.Errorf("no customer %q on the book", id)
	}
	return nil
}

func (b *Book) invoice(id string) *Invoice {
	for i := range b.Invoices {
		if b.Invoices[i].ID == id {
			return &b.Invoices[i]
		}
	}
	return nil
}

// PutInvoice adds an invoice, or corrects the header of the one with the same
// ID. Its history is never touched from here.
func (b *Book) PutInvoice(in Invoice) (Invoice, error) {
	in.Number = oneLine(in.Number)
	if _, found := b.Customer(in.CustomerID); !found {
		return Invoice{}, fmt.Errorf("pick the customer this invoice was raised on")
	}
	if in.Number == "" {
		return Invoice{}, fmt.Errorf("an invoice needs its number")
	}
	if in.DueOn == "" {
		return Invoice{}, fmt.Errorf("an invoice needs a due date: the ladder is counted from it")
	}
	if in.IssuedOn != "" && in.IssuedOn > in.DueOn {
		return Invoice{}, fmt.Errorf("the invoice is due on %s, before it was issued on %s", in.DueOn, in.IssuedOn)
	}
	if in.Amount <= 0 {
		return Invoice{}, fmt.Errorf("an invoice needs an amount above zero")
	}
	for _, other := range b.Invoices {
		if other.ID != in.ID && other.CustomerID == in.CustomerID && strings.EqualFold(other.Number, in.Number) {
			return Invoice{}, fmt.Errorf("invoice %s is already on the book for this customer", other.Number)
		}
	}
	if in.ID == "" {
		in.ID = b.nextID("inv")
		in.Events = []Event{}
		b.Invoices = append(b.Invoices, in)
		return in, nil
	}
	existing := b.invoice(in.ID)
	if existing == nil {
		return Invoice{}, fmt.Errorf("no invoice %q on the book", in.ID)
	}
	var paid Paise
	for _, ev := range existing.Events {
		if ev.Kind == EventPayment {
			paid += ev.Amount
		}
	}
	if in.Amount < paid {
		return Invoice{}, fmt.Errorf("%s has already been received against this invoice; its amount cannot be less", paid.Rupees())
	}
	if len(existing.Events) > 0 && in.IssuedOn > existing.Events[0].On {
		return Invoice{}, fmt.Errorf("the first entry in this invoice's history is dated %s; it cannot have been issued after that", existing.Events[0].On)
	}
	in.Events = existing.Events
	*existing = in
	return in, nil
}

// RemoveInvoice deletes an invoice and its history.
func (b *Book) RemoveInvoice(id string) error {
	before := len(b.Invoices)
	b.Invoices = slices.DeleteFunc(b.Invoices, func(inv Invoice) bool { return inv.ID == id })
	if len(b.Invoices) == before {
		return fmt.Errorf("no invoice %q on the book", id)
	}
	return nil
}

const maxTextLen = 4000

// Record adds one entry to an invoice's history: a message sent, a payment, a
// promise to pay, a hold, a release or a note. today bounds the date — nothing
// can be recorded as having happened in the future.
func (b *Book) Record(invoiceID string, ev Event, today Date) error {
	inv := b.invoice(invoiceID)
	if inv == nil {
		return fmt.Errorf("no invoice %q on the book", invoiceID)
	}
	if ev.On == "" {
		ev.On = today
	}
	if ev.On > today {
		return fmt.Errorf("%s has not happened yet", ev.On)
	}
	if inv.IssuedOn != "" && ev.On < inv.IssuedOn {
		return fmt.Errorf("%s is before the invoice was issued on %s", ev.On, inv.IssuedOn)
	}
	if n := len(inv.Events); n > 0 && ev.On < inv.Events[n-1].On {
		return fmt.Errorf("the last entry on this invoice is dated %s; a new one cannot be dated before it", inv.Events[n-1].On)
	}
	ev.Note = oneLine(ev.Note)
	if len(ev.Note) > maxTextLen {
		return fmt.Errorf("the note is longer than %d characters", maxTextLen)
	}

	state := b.Assess(*inv, ev.On)
	clean := Event{On: ev.On, Kind: ev.Kind, Note: ev.Note}
	switch ev.Kind {
	case EventSent:
		if state.Status != StatusDue {
			return fmt.Errorf("no message is due on invoice %s on %s: %s", inv.Number, ev.On, state.Why)
		}
		if ev.StepKey != state.Next.Key {
			return fmt.Errorf("the step due on invoice %s is %q; steps go out in order", inv.Number, state.Next.Name)
		}
		customer, _ := b.Customer(inv.CustomerID)
		step := b.Ladder[state.Next.Index]
		clean.Text = strings.TrimSpace(ev.Text)
		if clean.Text == "" {
			clean.Text, _ = b.Render(*inv, step, customer.Channel, ev.On)
		}
		if len(clean.Text) > maxTextLen {
			return fmt.Errorf("the message is longer than %d characters", maxTextLen)
		}
		clean.StepKey, clean.StepName, clean.Tone = step.Key, step.Name, step.Tone
		clean.Channel, clean.To, clean.Amount = customer.Channel, customer.Mobile, state.Balance
	case EventPayment:
		if ev.Amount <= 0 {
			return fmt.Errorf("a payment needs an amount above zero")
		}
		if ev.Amount > state.Balance {
			return fmt.Errorf("%s is more than the %s still unpaid on invoice %s", ev.Amount.Rupees(), state.Balance.Rupees(), inv.Number)
		}
		clean.Amount = ev.Amount
	case EventPromise:
		if state.Status == StatusPaid {
			return fmt.Errorf("invoice %s is already paid in full", inv.Number)
		}
		if ev.PromiseOn == "" {
			return fmt.Errorf("a promise to pay needs the date they promised")
		}
		if ev.PromiseOn < ev.On {
			return fmt.Errorf("a promise made on %s cannot be for %s, which had already passed", ev.On, ev.PromiseOn)
		}
		if ev.Amount == 0 {
			ev.Amount = state.Balance
		}
		if ev.Amount < 0 || ev.Amount > state.Balance {
			return fmt.Errorf("the promised amount must be between nothing and the %s still unpaid", state.Balance.Rupees())
		}
		clean.Amount, clean.PromiseOn = ev.Amount, ev.PromiseOn
	case EventHold:
		if state.Status == StatusPaid || state.held {
			return fmt.Errorf("invoice %s is already paid or on hold", inv.Number)
		}
		if ev.Note == "" {
			return fmt.Errorf("say why it is on hold, so whoever reads this later knows")
		}
	case EventRelease:
		if !state.held {
			return fmt.Errorf("invoice %s is not on hold", inv.Number)
		}
	case EventNote:
		if ev.Note == "" {
			return fmt.Errorf("the note is empty")
		}
	default:
		return fmt.Errorf("%q is not something that can be recorded", ev.Kind)
	}
	inv.Events = append(inv.Events, clean)
	return nil
}

// Undo removes the last entry from an invoice's history — the fix for a
// payment keyed against the wrong invoice or a "sent" tapped by mistake.
// Only the last one: taking an entry out of the middle would rewrite history.
func (b *Book) Undo(invoiceID string) (Event, error) {
	inv := b.invoice(invoiceID)
	if inv == nil {
		return Event{}, fmt.Errorf("no invoice %q on the book", invoiceID)
	}
	n := len(inv.Events)
	if n == 0 {
		return Event{}, fmt.Errorf("invoice %s has no history to undo", inv.Number)
	}
	last := inv.Events[n-1]
	inv.Events = inv.Events[:n-1]
	return last, nil
}
