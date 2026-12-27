package calc

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEval(t *testing.T) {
	for text, want := range map[string]string{
		"1250 * 1,25":         "= 1562,5",
		"1 250 000 / 2":       "= 625000",
		"0.1 + 0,2":           "= 0,3",
		"1/3":                 "≈ 0,333333333333",
		"2**64":               "= 18446744073709551616",
		"2^3^2":               "= 512",
		"-2^2":                "= -4",
		"2^-2":                "= 0,25",
		"(2 + 3) * -4":        "= -20",
		"2 - 3 - 4":           "= -5",
		"200 + 25%":           "= 250",
		"200 - 25 %":          "= 150",
		"25% av 200":          "= 50",
		"10% + 5%":            "= 0,15",
		"17 mod 5":            "= 2",
		"-7 mod 5":            "= 3",
		"5!":                  "= 120",
		"sqrt(16)":            "= 4",
		"roten(2)":            "≈ 1,41421356237",
		"√9 + 1":              "= 4",
		"sin(30)":             "= 0,5",
		"cos(90)":             "= 0",
		"avrunda(2,5)":        "= 3",
		"abs(-3)":             "= 3",
		"2 * PI":              "≈ 6,28318530718",
		"100!":                "≈ 9,33262154439·10^157",
		"1/100000":            "= 1·10^-5",
		"8 ÷ 2 × 3":           "= 12",
		"0^5":                 "= 0",
		"(1/2)^1000 * 2^1000": "= 1",
	} {
		if got, err := Eval(text); err != nil || got != want {
			t.Errorf("%s: %q %v, ville ha %q", text, got, err, want)
		}
	}
	for text, want := range map[string]error{
		"": ErrSyntax, "hej": ErrSyntax, "1 +": ErrSyntax, "(1": ErrSyntax, "1)": ErrSyntax, "1 2": ErrSyntax,
		"1,2,3": ErrSyntax, ",": ErrSyntax, "sqrt 2": ErrSyntax, "2 pizza": ErrSyntax,
		"1/0": ErrZero, "0^-1": ErrZero, "5 mod 0": ErrZero, "sqrt(-1)": ErrDomain, "(-8)^(1/3)": ErrDomain, "log(0)": ErrDomain,
		"9^9^9": ErrBig, "1001!": ErrBig, "10^100000": ErrBig, "2^2^2^2^2^2": ErrBig,
		strings.Repeat("(", 500): ErrSyntax, strings.Repeat("-", 500): ErrSyntax,
	} {
		if got, err := Eval(text); !errors.Is(err, want) {
			t.Errorf("%.20s: %q %v, ville ha %v", text, got, err, want)
		}
	}
}

// TestEvalIsQuick: inget som ryms i en chattrad får ta lång tid.
func TestEvalIsQuick(t *testing.T) {
	for _, text := range []string{
		strings.TrimSuffix(strings.Repeat("1000!*", 80), "*"),
		strings.TrimSuffix(strings.Repeat("1/997^1000+", 45), "+"),
		strings.Repeat("9", 500),
		"(1,000001^900)^900",
	} {
		start := time.Now()
		Eval(text)
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Errorf("%.20s tog %v", text, d)
		}
	}
}
