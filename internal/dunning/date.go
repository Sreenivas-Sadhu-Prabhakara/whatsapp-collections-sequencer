// Package dunning is the collections ladder: which message an overdue invoice
// is owed next, on which day, in what words, and what was already said.
//
// Everything here is pure: no clock, no file, no network. The caller passes
// "today" in, so every rule can be tested on a fixed date.
package dunning

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Date is a calendar day written YYYY-MM-DD. Kept as a string on purpose: ISO
// dates sort correctly as text, so comparing two of them is a plain < or >,
// and the data file stays readable. The empty string means "no date".
type Date string

const isoLayout = "2006-01-02"

// dateLayouts are tried in order. Day-first forms are accepted because that is
// how an Indian invoice register or a Tally export writes a date.
var dateLayouts = []string{isoLayout, "02-01-2006", "02/01/2006"}

// ParseDate reads a date. An empty string is "no date", not an error.
func ParseDate(raw string) (Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return Date(t.Format(isoLayout)), nil
		}
	}
	return "", fmt.Errorf("%q is not a date: write it as YYYY-MM-DD or DD-MM-YYYY", raw)
}

// Today is the local calendar day. The only clock read in the package, and
// nothing in the package calls it: the server passes the result in.
func Today() Date { return Date(time.Now().Format(isoLayout)) }

// UnmarshalJSON validates a date at the boundary, so nothing past the decoder
// ever holds a string that is not a real day.
func (d *Date) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return fmt.Errorf("a date must be text like \"2026-12-31\"")
	}
	parsed, err := ParseDate(text)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

func (d Date) time() time.Time {
	t, _ := time.Parse(isoLayout, string(d))
	return t
}

// AddDays moves the date by n days; n may be negative.
func (d Date) AddDays(n int) Date {
	if d == "" {
		return ""
	}
	return Date(d.time().AddDate(0, 0, n).Format(isoLayout))
}

// DaysSince is how many days d falls after earlier (negative if before).
func (d Date) DaysSince(earlier Date) int {
	return int(d.time().Sub(earlier.time()).Hours() / 24)
}

// Human is the date as it reads in a message: 5 Dec 2026.
func (d Date) Human() string {
	if d == "" {
		return ""
	}
	return d.time().Format("2 Jan 2006")
}

func maxDate(a, b Date) Date {
	if b > a {
		return b
	}
	return a
}
