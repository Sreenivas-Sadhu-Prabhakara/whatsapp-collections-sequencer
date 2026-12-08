package dunning

import (
	"strings"
	"testing"
)

// The fixture: one customer, one ₹50,000 invoice due on 2 Nov 2026, the
// default ladder (days +1, +7, +15, +30), a 3-day gap, 1 day of grace, and
// every day a sending day unless a test says otherwise.
func testBook(t *testing.T) (*Book, string) {
	t.Helper()
	b := New()
	b.Settings.Business = "Asha Castings"
	b.Settings.UPIID = "asha@okhdfcbank"
	b.Settings.NoSendWeekdays = []int{}
	customer, err := b.PutCustomer(Customer{Name: "Verma Auto Parts", Contact: "Mr Verma", Mobile: "98765 43210"})
	must(t, err)
	inv, err := b.PutInvoice(Invoice{CustomerID: customer.ID, Number: "AC/26-27/041", IssuedOn: "2026-10-03", DueOn: "2026-11-02", Amount: 50_000_00})
	must(t, err)
	return b, inv.ID
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func at(b *Book, id string, day Date) State { return b.Assess(*b.invoice(id), day) }

// send records whatever step is due on that day as sent.
func send(t *testing.T, b *Book, id string, day Date) {
	t.Helper()
	state := at(b, id, day)
	if state.Next == nil {
		t.Fatalf("nothing to send on %s: %s", day, state.Why)
	}
	must(t, b.Record(id, Event{Kind: EventSent, On: day, StepKey: state.Next.Key}, day))
}

func expect(t *testing.T, state State, status Status, step string, on Date) {
	t.Helper()
	if state.Status != status {
		t.Errorf("status = %s, want %s (%s)", state.Status, status, state.Why)
	}
	switch {
	case step == "" && state.Next != nil:
		t.Errorf("next step = %s, want none", state.Next.Key)
	case step != "" && state.Next == nil:
		t.Errorf("next step = none, want %s", step)
	case step != "" && (state.Next.Key != step || state.Next.On != on):
		t.Errorf("next step = %s on %s, want %s on %s", state.Next.Key, state.Next.On, step, on)
	}
}

func TestLadderRunsOnSchedule(t *testing.T) {
	b, id := testBook(t)

	expect(t, at(b, id, "2026-10-20"), StatusNotDue, "friendly", "2026-11-03")
	expect(t, at(b, id, "2026-11-02"), StatusNotDue, "friendly", "2026-11-03") // the due date itself is not overdue
	if got := at(b, id, "2026-11-02").DaysOverdue; got != 0 {
		t.Errorf("days overdue on the due date = %d", got)
	}
	expect(t, at(b, id, "2026-11-03"), StatusDue, "friendly", "2026-11-03")

	send(t, b, id, "2026-11-03")
	expect(t, at(b, id, "2026-11-04"), StatusWaiting, "follow-up", "2026-11-09")
	expect(t, at(b, id, "2026-11-09"), StatusDue, "follow-up", "2026-11-09")

	send(t, b, id, "2026-11-09")
	expect(t, at(b, id, "2026-11-16"), StatusWaiting, "firm", "2026-11-17")
	send(t, b, id, "2026-11-17")
	expect(t, at(b, id, "2026-12-02"), StatusDue, "final", "2026-12-02")
	send(t, b, id, "2026-12-02")

	done := at(b, id, "2026-12-10")
	expect(t, done, StatusExhausted, "", "")
	if done.StepsSent != 4 || done.DaysOverdue != 38 || done.LastStep != "Final notice" {
		t.Errorf("after the ladder: %+v", done)
	}
}

func TestInvoiceEnteredLateIsNotSentTheWholeLadderAtOnce(t *testing.T) {
	b, id := testBook(t)
	// Forty days overdue and never chased: three steps are past their dates.
	expect(t, at(b, id, "2026-12-12"), StatusDue, "friendly", "2026-11-03")
	send(t, b, id, "2026-12-12")
	// The second step's own date (9 Nov) is long gone, but the gap holds it.
	expect(t, at(b, id, "2026-12-14"), StatusWaiting, "follow-up", "2026-12-15")
	expect(t, at(b, id, "2026-12-15"), StatusDue, "follow-up", "2026-12-15")
}

func TestPromiseHoldsTheLadderAndABrokenOneEscalates(t *testing.T) {
	b, id := testBook(t)
	send(t, b, id, "2026-11-03")
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-10", Note: "Mr Verma on the phone"}, "2026-11-05"))

	// The second reminder's date (9 Nov) falls inside the promise: not sent.
	for _, day := range []Date{"2026-11-05", "2026-11-09", "2026-11-10", "2026-11-11"} {
		state := at(b, id, day)
		if state.Status != StatusPromised || state.Promise.State != PromiseActive || state.Next.On != "" {
			t.Errorf("%s: %s / %+v — the ladder should be waiting on the promise", day, state.Status, state.Promise)
		}
	}
	if p := at(b, id, "2026-11-06").Promise; p.Amount != 50_000_00 || p.WaitUntil != "2026-11-11" {
		t.Errorf("promise defaults: %+v", p)
	}

	// 10 Nov plus one day of grace has passed. The polite follow-up is skipped.
	broken := at(b, id, "2026-11-12")
	expect(t, broken, StatusDue, "firm", "2026-11-12")
	if broken.Promise.State != PromiseBroken || broken.BrokenPromises != 1 || !broken.Escalated {
		t.Errorf("broken promise: %+v, escalated %v, count %d", broken.Promise, broken.Escalated, broken.BrokenPromises)
	}
	if !strings.Contains(broken.Why, "missed") {
		t.Errorf("the reason should say the promise was missed: %q", broken.Why)
	}

	// Once the firm step has gone the ladder is back on its own dates.
	send(t, b, id, "2026-11-12")
	after := at(b, id, "2026-11-13")
	expect(t, after, StatusWaiting, "final", "2026-12-02")
	if after.Escalated || after.BrokenPromises != 1 {
		t.Errorf("after the firm step: escalated %v, broken %d", after.Escalated, after.BrokenPromises)
	}
}

func TestBrokenPromiseWithoutEscalationKeepsTheOrder(t *testing.T) {
	b, id := testBook(t)
	b.Settings.EscalateOnBrokenPromise = false
	send(t, b, id, "2026-11-03")
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-10"}, "2026-11-05"))
	state := at(b, id, "2026-11-12")
	expect(t, state, StatusDue, "follow-up", "2026-11-12")
	if state.Escalated {
		t.Error("escalation is switched off")
	}
}

func TestBrokenPromiseBringsALaterStepForward(t *testing.T) {
	b, id := testBook(t)
	// Promise taken before the due date, for the due date. Nothing sent yet.
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-10-28", PromiseOn: "2026-11-02"}, "2026-10-28"))
	// Firm is scheduled for 17 Nov; the missed promise makes it due on 4 Nov.
	expect(t, at(b, id, "2026-11-04"), StatusDue, "firm", "2026-11-04")
}

func TestPromiseKeptInPartCarriesOnPolitely(t *testing.T) {
	b, id := testBook(t)
	send(t, b, id, "2026-11-03")
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-10", Amount: 20_000_00}, "2026-11-05"))
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-09", Amount: 20_000_00}, "2026-11-09"))

	state := at(b, id, "2026-11-10")
	if state.Promise.State != PromiseKept || state.BrokenPromises != 0 || state.Balance != 30_000_00 {
		t.Errorf("kept promise: %+v, balance %d", state.Promise, state.Balance)
	}
	// A payment buys the gap in quiet: 9 Nov + 3 days, not the 9 Nov schedule.
	expect(t, state, StatusWaiting, "follow-up", "2026-11-12")
	if at(b, id, "2026-11-12").Escalated {
		t.Error("a kept promise must not escalate")
	}
}

func TestPromiseShortPaidIsBroken(t *testing.T) {
	b, id := testBook(t)
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-10", Amount: 20_000_00}, "2026-11-05"))
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-09", Amount: 19_999_99}, "2026-11-09"))
	state := at(b, id, "2026-11-12")
	if state.Promise.State != PromiseBroken || state.Promise.Received != 19_999_99 {
		t.Errorf("one paisa short is short: %+v", state.Promise)
	}
}

func TestRenegotiatedPromiseIsNotBroken(t *testing.T) {
	b, id := testBook(t)
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-10"}, "2026-11-05"))
	// A new date agreed before the old one ran out.
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-08", PromiseOn: "2026-11-20"}, "2026-11-08"))
	state := at(b, id, "2026-11-15")
	if state.Status != StatusPromised || state.BrokenPromises != 0 || state.Promise.PromiseOn != "2026-11-20" {
		t.Errorf("renegotiated: %s, broken %d, %+v", state.Status, state.BrokenPromises, state.Promise)
	}
	if got := at(b, id, "2026-11-22").BrokenPromises; got != 1 {
		t.Errorf("after the second date passes: %d broken, want 1", got)
	}
}

func TestPromiseReplacedAfterItRanOutCountsAsBroken(t *testing.T) {
	b, id := testBook(t)
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-05", PromiseOn: "2026-11-10"}, "2026-11-05"))
	must(t, b.Record(id, Event{Kind: EventPromise, On: "2026-11-14", PromiseOn: "2026-11-20"}, "2026-11-14"))
	state := at(b, id, "2026-11-15")
	if state.Status != StatusPromised || state.BrokenPromises != 1 {
		t.Errorf("status %s, broken %d; want promised with 1 broken", state.Status, state.BrokenPromises)
	}
	if got := at(b, id, "2026-11-22").BrokenPromises; got != 2 {
		t.Errorf("both missed: %d broken, want 2", got)
	}
}

func TestPaidInFull(t *testing.T) {
	b, id := testBook(t)
	send(t, b, id, "2026-11-03")
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-04", Amount: 10_000_00}, "2026-11-04"))
	must(t, b.Record(id, Event{Kind: EventPayment, On: "2026-11-06", Amount: 40_000_00}, "2026-11-06"))
	state := at(b, id, "2026-11-20")
	expect(t, state, StatusPaid, "", "")
	if state.Balance != 0 || state.Paid != 50_000_00 || state.PaidOn != "2026-11-06" {
		t.Errorf("paid: %+v", state)
	}
	// Looking back to before the second payment, it was still open.
	if earlier := at(b, id, "2026-11-05"); earlier.Status == StatusPaid || earlier.Balance != 40_000_00 {
		t.Errorf("as of 5 Nov: %s, balance %d", earlier.Status, earlier.Balance)
	}
}

func TestHoldAndRelease(t *testing.T) {
	b, id := testBook(t)
	must(t, b.Record(id, Event{Kind: EventHold, On: "2026-11-03", Note: "Disputes 40 pieces short-shipped"}, "2026-11-03"))
	held := at(b, id, "2026-11-20")
	if held.Status != StatusHold || held.Next.On != "" || !strings.Contains(held.Why, "short-shipped") {
		t.Errorf("held: %s, %q", held.Status, held.Why)
	}
	if len(b.Queue("2026-11-20")) != 0 {
		t.Error("an invoice on hold is in the queue")
	}
	must(t, b.Record(id, Event{Kind: EventRelease, On: "2026-11-21"}, "2026-11-21"))
	expect(t, at(b, id, "2026-11-21"), StatusDue, "friendly", "2026-11-03")
}

func TestDoNotContactStopsEverything(t *testing.T) {
	b, id := testBook(t)
	customer := b.Customers[0]
	customer.DoNotContact = true
	_, err := b.PutCustomer(customer)
	must(t, err)
	state := at(b, id, "2026-11-20")
	if state.Status != StatusBlocked || len(b.Queue("2026-11-20")) != 0 {
		t.Errorf("status %s; a customer who asked not to be messaged must never be queued", state.Status)
	}
	if err := b.Record(id, Event{Kind: EventSent, On: "2026-11-20", StepKey: "friendly"}, "2026-11-20"); err == nil {
		t.Error("a message was recorded as sent to a do-not-contact customer")
	}
}

func TestNoSendDaysRollForward(t *testing.T) {
	b, id := testBook(t)
	weekday := int(Date("2026-11-03").time().Weekday())
	must(t, b.SetSettings(Settings{NoSendWeekdays: []int{weekday}, MinGapDays: 3, PromiseGraceDays: 1}))
	expect(t, at(b, id, "2026-11-03"), StatusWaiting, "friendly", "2026-11-04")

	must(t, b.SetSettings(Settings{NoSendWeekdays: []int{weekday}, Holidays: []Date{"2026-11-05", "2026-11-04"}, MinGapDays: 3}))
	expect(t, at(b, id, "2026-11-05"), StatusWaiting, "friendly", "2026-11-06")
	expect(t, at(b, id, "2026-11-06"), StatusDue, "friendly", "2026-11-06")

	if err := b.SetSettings(Settings{NoSendWeekdays: []int{0, 1, 2, 3, 4, 5, 6}}); err == nil {
		t.Error("a week with no sending day was accepted")
	}
}

func TestRewrittenLadderDoesNotStartAgain(t *testing.T) {
	b, id := testBook(t)
	send(t, b, id, "2026-11-03")
	send(t, b, id, "2026-11-09")
	// Three brand-new steps: none of the old keys survive.
	must(t, b.SetLadder([]Step{
		{Name: "Nudge", Tone: Polite, OffsetDays: 2, WhatsApp: "a {pay}", SMS: "a"},
		{Name: "Push", Tone: Firm, OffsetDays: 10, WhatsApp: "b {pay}", SMS: "b"},
		{Name: "Last", Tone: Final, OffsetDays: 20, WhatsApp: "c {pay}", SMS: "c"},
	}))
	state := at(b, id, "2026-11-25")
	if state.Next == nil || state.Next.Name != "Last" {
		t.Errorf("two messages already went out, so the third step is next; got %+v", state.Next)
	}
}

func TestRewordedStepKeepsItsHistory(t *testing.T) {
	b, id := testBook(t)
	send(t, b, id, "2026-11-03")
	ladder := DefaultLadder()
	ladder[0].WhatsApp = "Reworded. {pay}"
	must(t, b.SetLadder(ladder))
	expect(t, at(b, id, "2026-11-09"), StatusDue, "follow-up", "2026-11-09")
	if got := b.invoice(id).Events[0].Text; strings.Contains(got, "Reworded") {
		t.Error("rewording a step rewrote the record of what was already sent")
	}
}

func TestQueueOrderAndSummary(t *testing.T) {
	b, first := testBook(t)
	customer := b.Customers[0].ID
	second, err := b.PutInvoice(Invoice{CustomerID: customer, Number: "AC/26-27/030", DueOn: "2026-10-01", Amount: 8_000_00})
	must(t, err)
	third, err := b.PutInvoice(Invoice{CustomerID: customer, Number: "AC/26-27/055", DueOn: "2026-11-20", Amount: 12_000_00})
	must(t, err)
	fourth, err := b.PutInvoice(Invoice{CustomerID: customer, Number: "AC/26-27/060", DueOn: "2026-12-31", Amount: 5_000_00})
	must(t, err)

	// first: walk it to the final step. second: older, still on its first.
	send(t, b, first, "2026-11-03")
	send(t, b, first, "2026-11-09")
	send(t, b, first, "2026-11-17")
	must(t, b.Record(third.ID, Event{Kind: EventPromise, On: "2026-11-25", PromiseOn: "2026-12-05", Amount: 7_000_00}, "2026-11-25"))

	today := Date("2026-12-02")
	queue := b.Queue(today)
	if len(queue) != 2 || queue[0].InvoiceID != first || queue[1].InvoiceID != second.ID {
		t.Fatalf("queue = %+v; want the final notice before the older friendly reminder", queue)
	}
	if queue[0].Step.Tone != Final || !strings.HasPrefix(queue[0].SendURL, "https://wa.me/919876543210?text=") {
		t.Errorf("first item: %+v", queue[0])
	}

	sum := b.Summarise(today)
	if sum.Outstanding != 75_000_00 || sum.Overdue != 70_000_00 || sum.Promised != 7_000_00 {
		t.Errorf("summary = %+v", sum)
	}
	if sum.Counts[StatusDue] != 2 || sum.Counts[StatusPromised] != 1 || sum.Counts[StatusNotDue] != 1 {
		t.Errorf("counts = %v", sum.Counts)
	}
	_ = fourth
}
