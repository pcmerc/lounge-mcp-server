package tts

import (
	"strings"
)

var (
	ones = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
		"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tens = []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
)

// numberWords spells out a number like "1,250" or "3.5" in English.
// Very long numbers are read digit by digit.
func numberWords(s string) string {
	s = strings.ReplaceAll(s, ",", "")
	whole, frac, _ := strings.Cut(s, ".")
	var out string
	if len(whole) > 12 {
		out = digits(whole)
	} else {
		var n int64
		for _, r := range whole {
			n = n*10 + int64(r-'0')
		}
		out = cardinal(n)
	}
	if frac != "" {
		out += " point " + digits(frac)
	}
	return " " + out + " "
}

func digits(s string) string {
	parts := make([]string, 0, len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			parts = append(parts, ones[r-'0'])
		}
	}
	return strings.Join(parts, " ")
}

func cardinal(n int64) string {
	if n < 20 {
		return ones[n]
	}
	if n < 100 {
		if n%10 == 0 {
			return tens[n/10]
		}
		return tens[n/10] + " " + ones[n%10]
	}
	if n < 1000 {
		rest := ""
		if n%100 != 0 {
			rest = " " + cardinal(n%100)
		}
		return ones[n/100] + " hundred" + rest
	}
	for _, u := range []struct {
		v    int64
		name string
	}{{1_000_000_000, "billion"}, {1_000_000, "million"}, {1000, "thousand"}} {
		if n >= u.v {
			rest := ""
			if n%u.v != 0 {
				rest = " " + cardinal(n%u.v)
			}
			return cardinal(n/u.v) + " " + u.name + rest
		}
	}
	return "" // unreachable: n >= 1000 always matches a unit above
}
