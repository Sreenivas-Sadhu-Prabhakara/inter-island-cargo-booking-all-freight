package cargo

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Money is held in integer centavos, weight in integer grams and volume in
// integer litres (a thousandth of a cubic metre). Nothing in this package does
// arithmetic on a binary float.

var (
	// International grouping, the usual one in the Philippines: 1,000 · 100,000 · 1,000,000.
	intlGroups = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)
	// Indian grouping, accepted so a figure pasted from an Indian sheet is not misread: 1,00,000.
	indianGroups = regexp.MustCompile(`^\d{1,2}(,\d{2})*,\d{3}$`)
	digitsOnly   = regexp.MustCompile(`^\d+$`)
)

// parseFixed reads a non-negative decimal typed by a person into an integer
// count of 10^-decimals units. A comma is accepted only as a well-formed
// thousands separator; anything else, a decimal comma or a misplaced group, is
// refused with what was typed and never guessed at. More decimal places than
// the unit holds are refused rather than rounded away.
func parseFixed(raw string, decimals int, what string) (int64, error) {
	s := strings.TrimSpace(raw)
	for _, prefix := range []string{"₱", "PHP", "Php", "php"} {
		s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
	}
	if s == "" {
		return 0, fmt.Errorf("%s is empty", what)
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("%s %q: type the amount without a sign", what, raw)
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if hasPoint && strings.Contains(frac, ".") {
		return 0, fmt.Errorf("%s %q has more than one decimal point", what, raw)
	}
	if strings.Contains(frac, ",") {
		return 0, fmt.Errorf("%s %q: a comma after the decimal point is not a number", what, raw)
	}
	if strings.Contains(whole, ",") {
		if !intlGroups.MatchString(whole) && !indianGroups.MatchString(whole) {
			return 0, fmt.Errorf("%s %q: a comma can only separate thousands (100,000); for a decimal use a point", what, raw)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	if whole == "" {
		whole = "0"
	}
	if !digitsOnly.MatchString(whole) || (hasPoint && frac != "" && !digitsOnly.MatchString(frac)) {
		return 0, fmt.Errorf("%s %q is not a number", what, raw)
	}
	if hasPoint && frac == "" {
		return 0, fmt.Errorf("%s %q ends in a decimal point", what, raw)
	}
	if len(frac) > decimals {
		return 0, fmt.Errorf("%s %q has more than %d decimal places", what, raw, decimals)
	}
	if len(strings.TrimLeft(whole, "0")) > 12 {
		return 0, fmt.Errorf("%s %q is too large for this tool", what, raw)
	}
	frac += strings.Repeat("0", decimals-len(frac))
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a number", what, raw)
	}
	return n, nil
}

// ParsePesos reads an amount in pesos ("1,758", "₱ 3,516.50") into centavos.
func ParsePesos(raw, what string) (int64, error) { return parseFixed(raw, 2, what) }

// ParseKg reads a weight in kilograms, to the gram, into grams.
func ParseKg(raw, what string) (int64, error) { return parseFixed(raw, 3, what) }

// ParseCbm reads a volume in cubic metres, to the litre, into litres.
func ParseCbm(raw, what string) (int64, error) { return parseFixed(raw, 3, what) }

// mulDiv returns a*b/d rounded half up, in big integers so a large rate times a
// large quantity cannot overflow. a, b >= 0 and d > 0.
func mulDiv(a, b, d int64) int64 {
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	n.Add(n, big.NewInt(d/2))
	n.Quo(n, big.NewInt(d))
	if !n.IsInt64() {
		return -1 // the caller treats a negative amount as "too large"
	}
	return n.Int64()
}

func group3(d string) string {
	for i := len(d) - 3; i > 0; i -= 3 {
		d = d[:i] + "," + d[i:]
	}
	return d
}

// FormatPesos prints centavos as "₱1,758.00".
func FormatPesos(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s₱%s.%02d", sign, group3(strconv.FormatInt(c/100, 10)), c%100)
}

// fixed3 prints a count of thousandths with only the decimals it has.
func fixed3(n int64) string {
	whole := group3(strconv.FormatInt(n/1000, 10))
	frac := strings.TrimRight(fmt.Sprintf("%03d", n%1000), "0")
	if frac == "" {
		return whole
	}
	return whole + "." + frac
}

// FormatKg prints grams as kilograms: 1250500 is "1,250.5 kg".
func FormatKg(g int64) string { return fixed3(g) + " kg" }

// FormatCbm prints litres as cubic metres: 3400 is "3.4 cbm".
func FormatCbm(l int64) string { return fixed3(l) + " cbm" }
