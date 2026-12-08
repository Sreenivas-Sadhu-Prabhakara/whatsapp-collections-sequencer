package dunning

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// ImportInvoices reads invoices from a CSV with a header row naming the
// columns customer, invoice, due and amount, and optionally mobile, contact
// and issued, in any order. A bad row becomes a warning naming its line; it
// does not stop the rows around it. Customers not yet on the book are added.
func (b *Book) ImportInvoices(r io.Reader) (added int, warnings []string, err error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	header, err := reader.Read()
	if err != nil {
		return 0, nil, fmt.Errorf("could not read a header row: %w", err)
	}
	column := map[string]int{}
	for i, name := range header {
		column[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\xef\xbb\xbf")))] = i
	}
	for _, need := range []string{"customer", "invoice", "due", "amount"} {
		if _, ok := column[need]; !ok {
			return 0, nil, fmt.Errorf("the header row has no %q column; it needs customer, invoice, due and amount", need)
		}
	}
	warnings = []string{}
	for line := 2; ; line++ {
		row, err := reader.Read()
		if err == io.EOF {
			return added, warnings, nil
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("line %d: %v", line, err))
			continue
		}
		cell := func(name string) string {
			if at, ok := column[name]; ok && at < len(row) {
				return strings.TrimSpace(row[at])
			}
			return ""
		}
		if strings.Join(row, "") == "" {
			continue
		}
		if err := b.importRow(cell); err != nil {
			warnings = append(warnings, fmt.Sprintf("line %d: %v", line, err))
			continue
		}
		added++
	}
}

func (b *Book) importRow(cell func(string) string) error {
	due, err := ParseDate(cell("due"))
	if err != nil {
		return err
	}
	issued, err := ParseDate(cell("issued"))
	if err != nil {
		return err
	}
	amount, err := ParseRupees(cell("amount"))
	if err != nil {
		return err
	}
	name := oneLine(cell("customer"))
	customer, found := b.customerByName(name)
	seq := b.Seq
	if !found {
		if customer, err = b.PutCustomer(Customer{Name: name, Contact: cell("contact"), Mobile: cell("mobile")}); err != nil {
			return err
		}
	}
	if _, err := b.PutInvoice(Invoice{CustomerID: customer.ID, Number: cell("invoice"), IssuedOn: issued, DueOn: due, Amount: amount}); err != nil {
		if !found { // do not leave behind a customer whose only invoice was refused
			_ = b.RemoveCustomer(customer.ID)
			b.Seq = seq
		}
		return err
	}
	return nil
}

// safeCell stops a spreadsheet treating owner-typed text as a formula.
func safeCell(text string) string {
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		return "'" + text
	}
	return text
}

func writeRows(w io.Writer, rows [][]string) error {
	writer := csv.NewWriter(w)
	for _, row := range rows {
		for i := range row {
			row[i] = safeCell(row[i])
		}
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// WriteLogCSV writes the record of what was said and what happened: every
// entry on every invoice, with the exact text of each message.
func (b *Book) WriteLogCSV(w io.Writer) error {
	rows := [][]string{{"date", "customer", "invoice", "entry", "step", "tone", "channel", "to", "amount", "promised_for", "note", "text"}}
	for _, inv := range b.Invoices {
		customer, _ := b.Customer(inv.CustomerID)
		for _, ev := range inv.Events {
			amount := ""
			if ev.Amount != 0 {
				amount = ev.Amount.Plain()
			}
			rows = append(rows, []string{string(ev.On), customer.Name, inv.Number, string(ev.Kind), ev.StepName,
				string(ev.Tone), string(ev.Channel), ev.To, amount, string(ev.PromiseOn), ev.Note, ev.Text})
		}
	}
	return writeRows(w, rows)
}

// WriteQueueCSV writes today's messages as a sheet for a bulk SMS or WhatsApp
// provider, with the DLT identifiers the owner has recorded.
func (b *Book) WriteQueueCSV(w io.Writer, today Date) error {
	rows := [][]string{{"mobile", "customer", "invoice", "step", "channel", "balance", "text", "dlt_entity_id", "dlt_header", "dlt_template_id"}}
	for _, item := range b.Queue(today) {
		rows = append(rows, []string{item.To, item.Customer, item.Number, item.Step.Name, string(item.Channel),
			item.State.Balance.Plain(), item.Text, b.Settings.DLTEntityID, b.Settings.DLTHeader, item.DLTTemplateID})
	}
	return writeRows(w, rows)
}
