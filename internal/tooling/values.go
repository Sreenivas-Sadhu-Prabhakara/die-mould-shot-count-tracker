package tooling

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Times are wall-clock "YYYY-MM-DDTHH:MM" strings, as an HTML datetime-local
// input gives them. That form sorts as text, and neither India nor the
// Philippines has daylight saving, so no zone is stored.
const (
	stampLayout  = "2006-01-02T15:04"
	recordLayout = "2006-01-02T15:04:05"
)

func parseStamp(s string) (time.Time, error) {
	t, err := time.Parse(stampLayout, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date and time", s)
	}
	if t.Year() < 1980 {
		return time.Time{}, fmt.Errorf("%s is too far back: check the year", showStamp(t.Format(stampLayout)))
	}
	return t, nil
}

func showStamp(s string) string { return strings.Replace(s, "T", " ", 1) }

// wall drops the zone from a clock reading, so it compares with stored stamps.
func wall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// maxCount keeps every sum far inside int64: a tool would need 100 years at a
// shot a second to reach a third of it.
const maxCount = 10_000_000_000

// grouped accepts 250000, 250,000 and 2,50,000 but not 2,5 or 250.000, where a
// guess at what was meant could be wrong by a factor of a thousand.
var grouped = regexp.MustCompile(`^(\d+|\d{1,3}(,\d{2,3})*,\d{3})$`)

func parseCount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if !grouped.MatchString(s) {
		return 0, fmt.Errorf("%q is not a whole number", s)
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(s, ",", ""), 10, 64)
	if err != nil || n > maxCount {
		return 0, fmt.Errorf("%q is too large", s)
	}
	return n, nil
}

// parseMoney reads an amount into paise or centavos without passing through a
// binary float.
func parseMoney(s string) (int64, error) {
	s = strings.TrimSpace(s)
	whole, part, dot := strings.Cut(s, ".")
	if dot && (len(part) < 1 || len(part) > 2 || strings.Trim(part, "0123456789") != "") {
		return 0, fmt.Errorf("%q is not an amount: use up to two decimals", s)
	}
	n, err := parseCount(whole)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount", s)
	}
	cents, _ := strconv.ParseInt((part + "00")[:2], 10, 64)
	return n*100 + cents, nil
}

var symbols = map[string]string{"INR": "₹", "PHP": "₱"}

// FormatCount groups digits the way the tool's currency is written:
// 12,50,000 for rupees, 1,250,000 for pesos.
func FormatCount(n int64, currency string) string {
	return groupDigits(strconv.FormatInt(n, 10), currency)
}

func groupDigits(s, currency string) string {
	size := 3
	out := ""
	for len(s) > size {
		out = "," + s[len(s)-size:] + out
		s = s[:len(s)-size]
		if currency == "INR" {
			size = 2
		}
	}
	return s + out
}

// FormatMoney writes minor units as an amount.
func FormatMoney(minor int64, currency string) string {
	return symbols[currency] + groupDigits(strconv.FormatInt(minor/100, 10), currency) + fmt.Sprintf(".%02d", minor%100)
}

// roundMinor rounds an exact amount in minor units to a whole one, half up.
// Amounts here are never negative.
func roundMinor(r *big.Rat) int64 {
	n, _ := strconv.ParseInt(r.FloatString(0), 10, 64)
	return n
}

// formatRate writes a cost per shot, held exactly in minor units, to four
// decimals of a rupee or peso, half up.
func formatRate(r *big.Rat, currency string) string {
	s := new(big.Rat).Mul(r, big.NewRat(1, 100)).FloatString(4)
	whole, part, _ := strings.Cut(s, ".")
	return symbols[currency] + groupDigits(whole, currency) + "." + part
}
