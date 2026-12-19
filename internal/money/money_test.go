package money

import "testing"

func TestParseNaira(t *testing.T) {
	good := map[string]int64{
		"100000": 10000000, "100,000": 10000000, "₦1,500.50": 150050,
		"0.5": 50, "12.3": 1230, ".75": 75, "5.": 500, "0": 0,
	}
	for in, want := range good {
		if got, err := ParseNaira(in); err != nil || got != want {
			t.Errorf("ParseNaira(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", ".", "abc", "-5", "1.234", "1,2,3.4.5", "99999999999", "1e5"} {
		if _, err := ParseNaira(in); err == nil {
			t.Errorf("ParseNaira(%q): want an error", in)
		}
	}
}

func TestParsePercent(t *testing.T) {
	good := map[string]int64{"10": 1000, "12.5": 1250, "33.33%": 3333, "100": 10000, "0.05": 5}
	for in, want := range good {
		if got, err := ParsePercent(in); err != nil || got != want {
			t.Errorf("ParsePercent(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := ParsePercent("10.555"); err == nil {
		t.Error("ParsePercent(10.555): want an error")
	}
}

func TestFormat(t *testing.T) {
	naira := map[int64]string{10000000: "₦100,000.00", 150050: "₦1,500.50", 5: "₦0.05", 0: "₦0.00", -150050: "-₦1,500.50"}
	for in, want := range naira {
		if got := FormatNaira(in); got != want {
			t.Errorf("FormatNaira(%d) = %q, want %q", in, got, want)
		}
	}
	percent := map[int64]string{1000: "10%", 1250: "12.5%", 3333: "33.33%", 5: "0.05%", 10000: "100%", 1005: "10.05%", 1050: "10.5%"}
	for in, want := range percent {
		if got := FormatPercent(in); got != want {
			t.Errorf("FormatPercent(%d) = %q, want %q", in, got, want)
		}
	}
}
