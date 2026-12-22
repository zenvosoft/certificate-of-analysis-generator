package domain

import (
	"math/big"
	"regexp"
	"strings"
)

// Rounding rules for a value that lies exactly between two steps.
const (
	RoundHalfUp   = "half_up"   // 0.25 becomes 0.3: away from zero
	RoundHalfEven = "half_even" // 0.25 becomes 0.2: to the even digit
)

var decimalForm = regexp.MustCompile(`^-?\d{1,12}(\.\d{1,9})?$`)

// parseDecimal reads a plain decimal number exactly. Results are compared as
// decimals because 0.15 has no exact binary form and would round wrongly.
func parseDecimal(s string) (*big.Rat, bool) {
	if !decimalForm.MatchString(s) {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

func places(s string) int {
	if _, after, ok := strings.Cut(s, "."); ok {
		return len(after)
	}
	return 0
}

// roundTo prints r with a fixed number of decimals.
func roundTo(r *big.Rat, decimals int, rule string) string {
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	n := new(big.Int).Mul(new(big.Int).Abs(r.Num()), scale)
	q, rest := new(big.Int).QuoRem(n, r.Denom(), new(big.Int))
	switch rest.Lsh(rest, 1).Cmp(r.Denom()) {
	case 1:
		q.Add(q, big.NewInt(1))
	case 0:
		if rule != RoundHalfEven || q.Bit(0) == 1 {
			q.Add(q, big.NewInt(1))
		}
	}
	text := q.String()
	if decimals > 0 {
		for len(text) <= decimals {
			text = "0" + text
		}
		text = text[:len(text)-decimals] + "." + text[len(text)-decimals:]
	}
	if r.Sign() < 0 && q.Sign() != 0 {
		text = "-" + text
	}
	return text
}

// splitReading separates "<0.05" into its sign and number. The sign is empty
// for an ordinary number.
func splitReading(raw string) (sign, number string) {
	if strings.HasPrefix(raw, "<") || strings.HasPrefix(raw, ">") {
		return raw[:1], strings.TrimSpace(raw[1:])
	}
	return "", raw
}

// Outcome states of one test.
const (
	StateMissing = "missing"
	StateOK      = "ok"
	StateFail    = "fail"
)

// Outcome is the judgement of the results of one test against one limit line.
type Outcome struct {
	State    string
	Reported string // the text printed on the certificate
	Reason   string // why it fails
}

// judge compares results with a specification line.
//
// Each number is rounded to the decimals of the line and then compared, limits
// included. Several results are reported as their mean, but each single result
// must conform as well, so that a mean cannot hide a failing one. If any result
// is "less than" or "more than" a number, no mean exists and the least
// favourable result is reported.
func judge(line Line, kind string, raws []string, rule string) Outcome {
	if len(raws) == 0 {
		return Outcome{State: StateMissing}
	}
	if kind == KindCheck {
		for _, raw := range raws {
			if raw != ResultPass {
				return Outcome{State: StateFail, Reported: "Does not conform", Reason: "Does not meet: " + line.Requirement}
			}
		}
		return Outcome{State: StateOK, Reported: "Conforms"}
	}
	out := Outcome{State: StateOK}
	sum := new(big.Rat)
	qualified := false
	worst, worstRaw := new(big.Rat), ""
	for _, raw := range raws {
		sign, number := splitReading(raw)
		v, ok := parseDecimal(number)
		if !ok {
			return Outcome{State: StateFail, Reported: raw, Reason: "Not a number: " + raw}
		}
		qualified = qualified || sign != ""
		sum.Add(sum, v)
		if worstRaw == "" || (line.Max != "" && v.Cmp(worst) > 0) || (line.Max == "" && v.Cmp(worst) < 0) {
			worst, worstRaw = v, raw
		}
		if why := line.breach(sign, v, rule); why != "" && out.State == StateOK {
			out.State, out.Reason = StateFail, why
			worst, worstRaw = v, raw
		}
	}
	if qualified {
		sign, number := splitReading(worstRaw)
		if sign == "" {
			out.Reported = roundTo(worst, line.Decimals, rule)
		} else {
			out.Reported = sign + " " + number
		}
		return out
	}
	mean := sum.Quo(sum, new(big.Rat).SetInt64(int64(len(raws))))
	out.Reported = roundTo(mean, line.Decimals, rule)
	return out
}

// breach explains why one value is outside the limits, or returns "". A value
// below the detection limit cannot prove a minimum above zero, and a value
// above the measuring range cannot prove a maximum.
func (l Line) breach(sign string, v *big.Rat, rule string) string {
	text := sign + " " + strings.TrimRight(strings.TrimRight(v.FloatString(9), "0"), ".")
	if sign == "" {
		text = roundTo(v, l.Decimals, rule)
		v, _ = parseDecimal(text)
	}
	if low, ok := parseDecimal(l.Min); ok {
		if sign == "<" && low.Sign() > 0 {
			return text + " does not prove the minimum " + l.Min
		}
		if v.Cmp(low) < 0 {
			return text + " is below the minimum " + l.Min
		}
	}
	if high, ok := parseDecimal(l.Max); ok {
		if sign == ">" {
			return text + " does not prove the maximum " + l.Max
		}
		if v.Cmp(high) > 0 {
			return text + " is above the maximum " + l.Max
		}
	}
	return ""
}
