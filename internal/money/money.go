// Package money converts between what people type and the whole numbers the app stores.
// Amounts are kobo, percentages are basis points (1000 = 10%). No floats anywhere.
package money

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var ErrInvalid = errors.New("invalid number")

// ParseNaira turns "100000", "100,000" or "₦1,500.50" into kobo.
func ParseNaira(s string) (int64, error) { return parseHundredths(s, 10) }

// ParsePercent turns "10", "12.5" or "33.33%" into basis points.
func ParsePercent(s string) (int64, error) { return parseHundredths(s, 3) }

func parseHundredths(s string, maxWholeDigits int) (int64, error) {
	s = strings.NewReplacer(",", "", " ", "", "₦", "", "%", "").Replace(strings.TrimSpace(s))
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" && frac == "" {
		return 0, ErrInvalid
	}
	if whole == "" {
		whole = "0"
	}
	if len(whole) > maxWholeDigits || len(frac) > 2 || !isDigits(whole) || (frac != "" && !isDigits(frac)) {
		return 0, ErrInvalid
	}
	for len(frac) < 2 {
		frac += "0"
	}
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	return w*100 + f, nil
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// FormatNaira shows kobo as ₦1,234.50.
func FormatNaira(kobo int64) string {
	sign := ""
	if kobo < 0 {
		sign, kobo = "-", -kobo
	}
	whole := strconv.FormatInt(kobo/100, 10)
	var b strings.Builder
	for i := 0; i < len(whole); i++ {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(whole[i])
	}
	return fmt.Sprintf("%s₦%s.%02d", sign, b.String(), kobo%100)
}

// FormatPercent shows basis points as 10%, 12.5% or 33.33%.
func FormatPercent(bps int64) string {
	whole, frac := bps/100, bps%100
	switch {
	case frac == 0:
		return fmt.Sprintf("%d%%", whole)
	case frac%10 == 0:
		return fmt.Sprintf("%d.%d%%", whole, frac/10)
	default:
		return fmt.Sprintf("%d.%02d%%", whole, frac)
	}
}
