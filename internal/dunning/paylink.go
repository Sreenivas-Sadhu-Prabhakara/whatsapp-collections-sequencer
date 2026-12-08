package dunning

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// A UPI ID (virtual payment address) is name@handle. The exact character rules
// belong to each payment service provider; this only refuses what is plainly
// not one, so a typo is caught before it goes out in forty messages.
var upiIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{2,256}@[A-Za-z][A-Za-z0-9.-]{1,63}$`)

// ValidUPIID reports why a UPI ID cannot be right, or nil.
func ValidUPIID(id string) error {
	if !upiIDPattern.MatchString(id) {
		return fmt.Errorf("%q does not look like a UPI ID: it should read like yourname@bankhandle", id)
	}
	return nil
}

// NormaliseMobile turns an Indian mobile number as typed — "98765 43210",
// "+91-98765-43210", "09876543210" — into 919876543210, the form both wa.me and
// an sms: link take. Empty stays empty: a customer can be on the book before
// their number is known.
func NormaliseMobile(raw string) (string, error) {
	var digits strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case strings.ContainsRune(" +-()", r):
		default:
			return "", fmt.Errorf("%q is not a mobile number", raw)
		}
	}
	number := digits.String()
	if number == "" {
		return "", nil
	}
	switch {
	case len(number) == 12 && strings.HasPrefix(number, "91"):
		number = number[2:]
	case len(number) == 11 && strings.HasPrefix(number, "0"):
		number = number[1:]
	}
	if len(number) != 10 || number[0] < '6' {
		return "", fmt.Errorf("%q is not an Indian mobile number: ten digits starting 6, 7, 8 or 9", raw)
	}
	return "91" + number, nil
}

// escape percent-encodes for a link an app will open. QueryEscape writes a
// space as "+", which UPI and SMS apps show literally, so it becomes %20.
func escape(text string) string {
	return strings.ReplaceAll(url.QueryEscape(text), "+", "%20")
}

// UPILink builds the NPCI UPI deep link for one invoice's balance:
//
//	upi://pay?pa=<UPI ID>&pn=<payee name>&am=<amount>&cu=INR&tn=<note>
//
// Only the parameters any payee may use. The merchant-only ones (mc, tr, mode,
// sign) are left out: they need a merchant onboarding this tool knows nothing
// about, and a payer's app may refuse a link that carries them wrongly.
// The UPI ID is validated to characters that need no escaping, so it is
// written as is — some apps do not decode %40.
func UPILink(upiID, payee string, amount Paise, note string) string {
	link := "upi://pay?pa=" + upiID
	if payee != "" {
		link += "&pn=" + escape(payee)
	}
	if amount > 0 {
		link += "&am=" + amount.Plain()
	}
	link += "&cu=INR"
	if note != "" {
		link += "&tn=" + escape(note)
	}
	return link
}

// WhatsAppLink is WhatsApp's click-to-chat address: it opens the owner's own
// WhatsApp on a chat with that number and the message typed in, unsent.
func WhatsAppLink(mobile, text string) string {
	if mobile == "" {
		return ""
	}
	return "https://wa.me/" + mobile + "?text=" + escape(text)
}

// SMSLink is an sms: address (RFC 5724): it opens the phone's own messaging
// app with the number and the body filled in, unsent.
func SMSLink(mobile, text string) string {
	if mobile == "" {
		return ""
	}
	return "sms:+" + mobile + "?body=" + escape(text)
}
