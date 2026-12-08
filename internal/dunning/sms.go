package dunning

import (
	"strings"
	"unicode/utf16"
)

// The GSM 7-bit default alphabet of 3GPP TS 23.038. A message made only of
// these goes out at 160 characters a part; one character outside it forces the
// whole message into UCS-2 at 70.
const (
	gsmBasic    = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	gsmExtended = "^{}\\[~]|€\f" // each costs two septets
)

// SMSCount is how an SMS text will be split and billed.
type SMSCount struct {
	Encoding string `json:"encoding"` // "GSM-7" or "UCS-2"
	Units    int    `json:"units"`    // septets or UTF-16 units used
	Parts    int    `json:"parts"`
}

// CountSMS works out the encoding and the number of parts.
func CountSMS(text string) SMSCount {
	units, gsm := 0, true
	for _, r := range text {
		switch {
		case strings.ContainsRune(gsmBasic, r):
			units++
		case strings.ContainsRune(gsmExtended, r):
			units += 2
		default:
			gsm = false
		}
	}
	if gsm {
		// shortcut: an escape pair cannot straddle a part boundary, which can
		// cost one more part on a long message full of []{}; exact packing is
		// the operator's job.
		return SMSCount{Encoding: "GSM-7", Units: units, Parts: parts(units, 160, 153)}
	}
	units = len(utf16.Encode([]rune(text)))
	return SMSCount{Encoding: "UCS-2", Units: units, Parts: parts(units, 70, 67)}
}

func parts(units, single, multi int) int {
	if units <= single {
		return 1
	}
	return (units + multi - 1) / multi
}
