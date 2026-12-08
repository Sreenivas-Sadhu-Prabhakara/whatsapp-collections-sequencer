package dunning

import (
	"fmt"
	"strconv"
	"strings"
)

// Paise is money in integer paise. No amount in this tool is ever a float.
type Paise int64

// maxRupeeDigits bounds an amount at 999,99,99,99,999 rupees: far beyond any
// invoice, and far inside int64 once multiplied by 100.
const maxRupeeDigits = 12

// ParseRupees reads an amount as an owner types it: "1,23,456.50", "₹500",
// "Rs. 500", "500.5". At most two decimal places; never negative.
func ParseRupees(raw string) (Paise, error) {
	text := strings.TrimSpace(raw)
	for _, prefix := range []string{"₹", "Rs.", "Rs", "rs.", "rs", "INR"} {
		text = strings.TrimSpace(strings.TrimPrefix(text, prefix))
	}
	text = strings.ReplaceAll(text, ",", "")
	text = strings.ReplaceAll(text, " ", "")
	if text == "" {
		return 0, fmt.Errorf("an amount is needed")
	}
	whole, frac, _ := strings.Cut(text, ".")
	if whole == "" {
		whole = "0"
	}
	if len(frac) > 2 {
		return 0, fmt.Errorf("%q has more than two decimal places", raw)
	}
	if len(whole) > maxRupeeDigits || !allDigits(whole) || !allDigits(frac) {
		return 0, fmt.Errorf("%q is not an amount in rupees", raw)
	}
	frac += strings.Repeat("0", 2-len(frac))
	rupees, _ := strconv.ParseInt(whole, 10, 64)
	paise, _ := strconv.ParseInt(frac, 10, 64)
	return Paise(rupees*100 + paise), nil
}

func allDigits(text string) bool {
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Plain is the amount with two decimals and no grouping: 123456.50. This is
// the form the UPI link's am parameter and a spreadsheet both want.
func (p Paise) Plain() string {
	sign := ""
	if p < 0 {
		sign, p = "-", -p
	}
	return fmt.Sprintf("%s%d.%02d", sign, p/100, p%100)
}

// grouped writes the rupee part with Indian digit grouping (12,34,567) and the
// paise only when there are any.
func (p Paise) grouped() string {
	sign := ""
	if p < 0 {
		sign, p = "-", -p
	}
	digits := strconv.FormatInt(int64(p/100), 10)
	out := digits
	if len(digits) > 3 {
		out = digits[len(digits)-3:]
		for rest := digits[:len(digits)-3]; rest != ""; {
			cut := max(len(rest)-2, 0)
			out = rest[cut:] + "," + out
			rest = rest[:cut]
		}
	}
	if p%100 != 0 {
		out += fmt.Sprintf(".%02d", p%100)
	}
	return sign + out
}

// Rupees is the amount for a WhatsApp message or the screen: ₹1,23,456.50.
func (p Paise) Rupees() string { return "₹" + p.grouped() }

// SMSRupees is the amount for an SMS: Rs.1,23,456.50. The rupee sign is not in
// the GSM 7-bit alphabet, and one of them turns a 160-character SMS into
// 70-character parts.
func (p Paise) SMSRupees() string { return "Rs." + p.grouped() }
