package dunning

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Status is where an invoice stands on the ladder today.
type Status string

const (
	StatusPaid      Status = "paid"      // nothing left to collect
	StatusHold      Status = "hold"      // the owner paused it, with a reason
	StatusBlocked   Status = "blocked"   // the customer asked not to be messaged
	StatusPromised  Status = "promised"  // a promise to pay is being waited on
	StatusDue       Status = "due"       // a message should go out today
	StatusWaiting   Status = "waiting"   // overdue, between steps
	StatusNotDue    Status = "not_due"   // not yet past its due date
	StatusExhausted Status = "exhausted" // every step sent and still unpaid
)

// PromiseState is how a promise to pay turned out.
type PromiseState string

const (
	PromiseActive PromiseState = "active" // the date has not passed yet
	PromiseKept   PromiseState = "kept"   // the promised amount came in
	PromiseBroken PromiseState = "broken" // the date and the grace passed without it
)

// PromiseView is the latest promise on an invoice and what became of it.
type PromiseView struct {
	MadeOn    Date         `json:"madeOn"`
	PromiseOn Date         `json:"promiseOn"`
	WaitUntil Date         `json:"waitUntil"` // the promised date plus the grace
	Amount    Paise        `json:"amountPaise"`
	Received  Paise        `json:"receivedPaise"` // paid since the promise was made
	State     PromiseState `json:"state"`
	Note      string       `json:"note"`
}

// NextStep is the rung an invoice is owed next.
type NextStep struct {
	Index int    `json:"index"`
	Key   string `json:"key"`
	Name  string `json:"name"`
	Tone  Tone   `json:"tone"`
	// On is the day it falls due. Empty while the ladder is stopped (hold,
	// do-not-contact, a promise being waited on): there is no date to give.
	On Date `json:"on"`
}

// State is everything worked out about one invoice on one day.
type State struct {
	Status         Status       `json:"status"`
	Balance        Paise        `json:"balancePaise"`
	Paid           Paise        `json:"paidPaise"`
	DaysOverdue    int          `json:"daysOverdue"`
	StepsSent      int          `json:"stepsSent"`
	StepsTotal     int          `json:"stepsTotal"`
	LastSentOn     Date         `json:"lastSentOn"`
	LastStep       string       `json:"lastStep"`
	Next           *NextStep    `json:"next"`
	Promise        *PromiseView `json:"promise"`
	BrokenPromises int          `json:"brokenPromises"`
	// Escalated is true when a missed promise made the ladder skip polite
	// steps it would otherwise have sent.
	Escalated bool   `json:"escalated"`
	HoldNote  string `json:"holdNote"`
	PaidOn    Date   `json:"paidOn"`
	Why       string `json:"why"` // one sentence saying why the status is what it is

	held bool
}

// Assess works out where an invoice stands on a given day. Entries dated
// after that day are ignored, so the same call answers "what was due last
// Tuesday" and "what will be due on the 25th if nothing changes".
//
// The rules, in the order they are applied:
//
//  1. Steps go out in order and never backwards: the next step is the one
//     after the furthest step already sent.
//  2. A step falls due on the due date plus its offset — but never sooner than
//     MinGapDays after the last message or the last payment, so an invoice
//     entered late does not get the whole ladder in one morning.
//  3. A promise to pay stops the ladder until the promised date plus the
//     grace. If the promised amount arrives, the promise is kept and the
//     ladder carries on at its normal pace on whatever is left.
//  4. If it does not, the promise is broken: the next step is due the next
//     day, and (if the owner has left that setting on) any polite steps still
//     unsent are skipped — a customer who has missed their own date is past
//     the gentle wording.
//  5. A hold, or a customer who has asked not to be messaged, stops
//     everything.
//  6. No date ever lands on a no-send weekday or a holiday; it rolls forward.
func (b *Book) Assess(inv Invoice, today Date) State {
	st := State{StepsTotal: len(b.Ladder)}
	index := map[string]int{}
	for i, step := range b.Ladder {
		index[step.Key] = i
	}

	type promise struct {
		ev           Event
		received     Paise
		supersededOn Date
	}
	var promises []promise
	furthest, lastSentAt, lastPromiseAt := -1, -1, -1
	var lastPaymentOn Date
	for i, ev := range inv.Events {
		if ev.On > today {
			break
		}
		switch ev.Kind {
		case EventSent:
			st.StepsSent++
			st.LastSentOn, st.LastStep = ev.On, ev.StepName
			if at, ok := index[ev.StepKey]; ok && at > furthest {
				furthest = at
			}
			lastSentAt = i
		case EventPayment:
			st.Paid += ev.Amount
			lastPaymentOn = ev.On
			if n := len(promises); n > 0 {
				promises[n-1].received += ev.Amount
			}
		case EventPromise:
			if n := len(promises); n > 0 {
				promises[n-1].supersededOn = ev.On
			}
			promises = append(promises, promise{ev: ev})
			lastPromiseAt = i
		case EventHold:
			st.held, st.HoldNote = true, ev.Note
		case EventRelease:
			st.held, st.HoldNote = false, ""
		}
	}
	st.Balance = inv.Amount - st.Paid
	if today > inv.DueOn {
		st.DaysOverdue = today.DaysSince(inv.DueOn)
	}

	// Rule 3 and 4: what became of each promise. An earlier promise replaced
	// by a new one before its date ran out was renegotiated, not broken.
	grace := b.Settings.PromiseGraceDays
	for i, p := range promises {
		waitUntil := p.ev.PromiseOn.AddDays(grace)
		judgedOn := today
		if p.supersededOn != "" {
			judgedOn = p.supersededOn
		}
		state := PromiseActive
		switch {
		case p.received >= p.ev.Amount:
			state = PromiseKept
		case judgedOn > waitUntil:
			state = PromiseBroken
			st.BrokenPromises++
		}
		if i == len(promises)-1 {
			st.Promise = &PromiseView{MadeOn: p.ev.On, PromiseOn: p.ev.PromiseOn, WaitUntil: waitUntil,
				Amount: p.ev.Amount, Received: p.received, State: state, Note: p.ev.Note}
		}
	}

	if st.Balance <= 0 {
		st.Status, st.PaidOn = StatusPaid, lastPaymentOn
		st.Why = "Paid in full on " + lastPaymentOn.Human() + "."
		return st
	}

	// Rule 1. The count is the fallback for steps since deleted from the
	// ladder: an invoice that was sent four messages is not sent four more
	// because the ladder was rewritten.
	next := max(furthest+1, st.StepsSent)
	freshBreak := st.Promise != nil && st.Promise.State == PromiseBroken && lastSentAt < lastPromiseAt
	if freshBreak && b.Settings.EscalateOnBrokenPromise {
		for at := next; at < len(b.Ladder); at++ {
			if b.Ladder[at].Tone != Polite {
				st.Escalated = at > next
				next = at
				break
			}
		}
	}

	var on Date
	if next < len(b.Ladder) {
		step := b.Ladder[next]
		quietUntil := Date("")
		if st.LastSentOn != "" {
			quietUntil = st.LastSentOn.AddDays(b.Settings.MinGapDays)
		}
		if lastPaymentOn != "" {
			quietUntil = maxDate(quietUntil, lastPaymentOn.AddDays(b.Settings.MinGapDays))
		}
		if freshBreak {
			on = maxDate(st.Promise.WaitUntil.AddDays(1), quietUntil) // rule 4
		} else {
			on = maxDate(inv.DueOn.AddDays(step.OffsetDays), quietUntil) // rule 2
		}
		on = b.Settings.nextSendDay(on) // rule 6
		st.Next = &NextStep{Index: next, Key: step.Key, Name: step.Name, Tone: step.Tone, On: on}
	}

	customer, _ := b.Customer(inv.CustomerID)
	switch {
	case st.held:
		st.Status = StatusHold
		st.Why = "On hold: " + st.HoldNote + ". Nothing is sent until you release it."
	case customer.DoNotContact:
		st.Status = StatusBlocked
		st.Why = customer.Name + " has asked not to be messaged. Nothing is scheduled; this one is a phone call."
	case st.Promise != nil && st.Promise.State == PromiseActive:
		st.Status = StatusPromised
		st.Why = fmt.Sprintf("Promised %s by %s (%s received since). The ladder waits until %s.",
			st.Promise.Amount.Rupees(), st.Promise.PromiseOn.Human(), st.Promise.Received.Rupees(), st.Promise.WaitUntil.Human())
	case st.Next == nil:
		st.Status = StatusExhausted
		st.Why = fmt.Sprintf("All %d steps have been sent, the last on %s. The ladder has nothing left to say: call, visit or send a formal notice.",
			st.StepsSent, st.LastSentOn.Human())
	case on <= today:
		st.Status = StatusDue
		st.Why = fmt.Sprintf("%s is due (scheduled %s).", st.Next.Name, on.Human())
		if freshBreak {
			st.Why += " The promise to pay by " + st.Promise.PromiseOn.Human() + " was missed."
			if st.Escalated {
				st.Why += " The remaining polite steps are skipped."
			}
		}
	case today <= inv.DueOn:
		st.Status = StatusNotDue
		st.Why = fmt.Sprintf("Not due until %s. First message: %s on %s.", inv.DueOn.Human(), st.Next.Name, on.Human())
	default:
		st.Status = StatusWaiting
		st.Why = fmt.Sprintf("Next: %s on %s.", st.Next.Name, on.Human())
	}
	if st.Next != nil && (st.Status == StatusHold || st.Status == StatusBlocked || st.Status == StatusPromised) {
		st.Next.On = ""
	}
	return st
}

var blankLines = regexp.MustCompile(`\n{3,}`)

// Render writes a step's message for one invoice as it would go out on a
// given day, and lists anything the owner should know before sending it.
func (b *Book) Render(inv Invoice, step Step, channel Channel, today Date) (string, []string) {
	customer, _ := b.Customer(inv.CustomerID)
	state := b.Assess(inv, today)
	var warnings []string

	template, money := step.WhatsApp, Paise.Rupees
	if channel == SMS {
		template, money = step.SMS, Paise.SMSRupees
	}
	contact := customer.Contact
	if contact == "" {
		contact = customer.Name
	}
	overdue := fmt.Sprintf("%d days", state.DaysOverdue)
	if state.DaysOverdue == 1 {
		overdue = "1 day"
	}
	pay, payWarnings := b.payBlock(channel, state.Balance, inv.Number)
	warnings = append(warnings, payWarnings...)
	if b.Settings.Business == "" && strings.Contains(template, "{business}") {
		warnings = append(warnings, "Your business name is not set in Settings, so the message does not say who it is from.")
	}
	if customer.Mobile == "" {
		warnings = append(warnings, "No mobile number is recorded for "+customer.Name+".")
	}

	text := fill(template, map[string]string{
		"customer":       customer.Name,
		"contact":        contact,
		"business":       b.Settings.Business,
		"invoice":        inv.Number,
		"amount":         money(state.Balance),
		"invoice_amount": money(inv.Amount),
		"due_date":       inv.DueOn.Human(),
		"overdue":        overdue,
		"pay":            pay,
	})
	text = strings.TrimSpace(blankLines.ReplaceAllString(text, "\n\n"))

	if channel == SMS {
		if count := CountSMS(text); count.Encoding != "GSM-7" {
			warnings = append(warnings, fmt.Sprintf("This SMS has characters outside the GSM 7-bit alphabet, so it goes out as %d parts of 67 instead of 153.", count.Parts))
		}
		if strings.Contains(text, "://") {
			warnings = append(warnings, "This SMS carries a link. Links in commercial SMS have to be whitelisted with your operator — check current rules.")
		}
	}
	return text, warnings
}

// payBlock is what {pay} becomes. WhatsApp gets the UPI ID, a pay link for the
// exact balance and the bank details. SMS gets the UPI ID alone: no link.
func (b *Book) payBlock(channel Channel, balance Paise, number string) (string, []string) {
	s := b.Settings
	if s.UPIID == "" && s.BankDetails == "" {
		return "", []string{"No UPI ID or bank details are set in Settings, so this message does not say how to pay."}
	}
	if channel == SMS {
		if s.UPIID != "" {
			return "UPI ID " + s.UPIID, nil
		}
		return s.BankDetails, nil
	}
	var lines, warnings []string
	if s.UPIID != "" {
		lines = append(lines, "UPI ID: "+s.UPIID)
		if s.UPILimit > 0 && balance > s.UPILimit {
			warnings = append(warnings, fmt.Sprintf("%s is above the %s UPI limit in Settings, so no pay link is included.", balance.Rupees(), s.UPILimit.Rupees()))
		} else {
			payee := s.PayeeName
			if payee == "" {
				payee = s.Business
			}
			lines = append(lines, "Pay "+balance.Rupees()+" by UPI: "+UPILink(s.UPIID, payee, balance, "Invoice "+number))
		}
	}
	if s.BankDetails != "" {
		lines = append(lines, "Bank transfer: "+s.BankDetails)
	}
	return strings.Join(lines, "\n"), warnings
}

// QueueItem is one message that should go out today, ready to send.
type QueueItem struct {
	InvoiceID string   `json:"invoiceId"`
	Customer  string   `json:"customer"`
	Number    string   `json:"number"`
	Channel   Channel  `json:"channel"`
	To        string   `json:"to"`
	Step      NextStep `json:"step"`
	State     State    `json:"state"`
	Text      string   `json:"text"`
	// SendURL opens the owner's own WhatsApp or SMS app with the message
	// typed in. The tool itself contacts nobody.
	SendURL       string    `json:"sendUrl"`
	SMS           *SMSCount `json:"sms"`
	DLTTemplateID string    `json:"dltTemplateId"`
	Warnings      []string  `json:"warnings"`
}

// Queue is every message due today: the firmest first, then the longest
// overdue, then the largest.
func (b *Book) Queue(today Date) []QueueItem {
	items := []QueueItem{}
	for _, inv := range b.Invoices {
		state := b.Assess(inv, today)
		if state.Status != StatusDue {
			continue
		}
		customer, _ := b.Customer(inv.CustomerID)
		step := b.Ladder[state.Next.Index]
		text, warnings := b.Render(inv, step, customer.Channel, today)
		item := QueueItem{InvoiceID: inv.ID, Customer: customer.Name, Number: inv.Number, Channel: customer.Channel,
			To: customer.Mobile, Step: *state.Next, State: state, Text: text, Warnings: warnings}
		if item.Warnings == nil {
			item.Warnings = []string{}
		}
		if customer.Channel == SMS {
			count := CountSMS(text)
			item.SMS, item.DLTTemplateID = &count, step.DLTTemplateID
			item.SendURL = SMSLink(customer.Mobile, text)
		} else {
			item.SendURL = WhatsAppLink(customer.Mobile, text)
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, c := items[i], items[j]
		if a.Step.Tone != c.Step.Tone {
			return a.Step.Tone.rank() > c.Step.Tone.rank()
		}
		if a.State.DaysOverdue != c.State.DaysOverdue {
			return a.State.DaysOverdue > c.State.DaysOverdue
		}
		return a.State.Balance > c.State.Balance
	})
	return items
}

// Summary is the book in a few numbers.
type Summary struct {
	Outstanding Paise          `json:"outstandingPaise"` // unpaid on every invoice
	Overdue     Paise          `json:"overduePaise"`     // unpaid and past due
	Promised    Paise          `json:"promisedPaise"`    // still to come on promises being waited on
	Counts      map[Status]int `json:"counts"`
}

// Summarise totals the book on a given day.
func (b *Book) Summarise(today Date) Summary {
	out := Summary{Counts: map[Status]int{}}
	for _, inv := range b.Invoices {
		state := b.Assess(inv, today)
		out.Counts[state.Status]++
		out.Outstanding += state.Balance
		if state.DaysOverdue > 0 {
			out.Overdue += state.Balance
		}
		if state.Status == StatusPromised {
			out.Promised += min(state.Balance, state.Promise.Amount-state.Promise.Received)
		}
	}
	return out
}
