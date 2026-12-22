package domain

import (
	"testing"
	"time"
)

func TestRoundTo(t *testing.T) {
	for _, c := range []struct {
		in       string
		decimals int
		rule     string
		want     string
	}{
		{"97.45", 1, RoundHalfUp, "97.5"},
		{"97.45", 1, RoundHalfEven, "97.4"},
		{"0.15", 1, RoundHalfUp, "0.2"}, // 0.1 with binary numbers
		{"0.25", 1, RoundHalfEven, "0.2"},
		{"-0.25", 1, RoundHalfUp, "-0.3"},
		{"-0.04", 1, RoundHalfUp, "0.0"},
		{"0.007", 2, RoundHalfUp, "0.01"},
		{"999.5", 0, RoundHalfUp, "1000"},
	} {
		v, ok := parseDecimal(c.in)
		if !ok {
			t.Fatalf("%s is not read", c.in)
		}
		if got := roundTo(v, c.decimals, c.rule); got != c.want {
			t.Errorf("roundTo(%s, %d, %s) = %s, want %s", c.in, c.decimals, c.rule, got, c.want)
		}
	}
	for _, bad := range []string{"", "1,5", "1e5", ".5", "abc", "1.", "--1"} {
		if _, ok := parseDecimal(bad); ok {
			t.Errorf("%q must not be read as a number", bad)
		}
	}
}

func TestJudge(t *testing.T) {
	both := Line{Min: "97.5", Max: "100.5", Decimals: 1}
	low, high := Line{Min: "5.0", Decimals: 1}, Line{Max: "1.0", Decimals: 1}
	for _, c := range []struct {
		name     string
		line     Line
		raws     []string
		state    string
		reported string
	}{
		{"mean", both, []string{"99.24", "99.36"}, StateOK, "99.3"},
		{"limit included after rounding", both, []string{"97.45"}, StateOK, "97.5"},
		{"below", both, []string{"97.44"}, StateFail, "97.4"},
		{"mean cannot hide a failure", both, []string{"95.0", "100.2"}, StateFail, "97.6"},
		{"below detection meets a maximum", high, []string{"< 0.05"}, StateOK, "< 0.05"},
		{"below detection cannot prove a minimum", low, []string{"< 9"}, StateFail, "< 9"},
		{"detection limit above the maximum", high, []string{"< 2"}, StateFail, "< 2"},
		{"above range cannot prove a maximum", high, []string{"> 0.5"}, StateFail, "> 0.5"},
		{"least favourable is reported", high, []string{"< 0.05", "0.32"}, StateOK, "0.3"},
		{"none", both, nil, StateMissing, ""},
	} {
		got := judge(c.line, KindNumber, c.raws, RoundHalfUp)
		if got.State != c.state || got.Reported != c.reported {
			t.Errorf("%s: got %+v, want %s %q", c.name, got, c.state, c.reported)
		}
	}
	if got := judge(Line{Requirement: "White"}, KindCheck, []string{ResultPass, ResultFail}, RoundHalfUp); got.State != StateFail {
		t.Errorf("one failed check must fail: %+v", got)
	}
}

func TestAddMonths(t *testing.T) {
	jan := time.Date(2027, 1, 31, 0, 0, 0, 0, time.Local)
	if got := AddMonths(jan, 1).Format("2006-01-02"); got != "2027-02-28" {
		t.Errorf("31 January plus one month is %s", got)
	}
	if got := AddMonths(jan, 24).Format("2006-01-02"); got != "2029-01-31" {
		t.Errorf("31 January plus 24 months is %s", got)
	}
}
