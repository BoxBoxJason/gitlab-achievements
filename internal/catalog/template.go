package catalog

import (
	"fmt"
	"strings"
)

// maxTier is the highest tier index every template generates.
const maxTier = 10

// Template describes a stacking achievement: one criteria, one difficulty
// curve and the range of tiers to generate from it. Expand turns it into one
// Entry per tier.
type Template struct {
	// Curve maps a tier index to the threshold it requires.
	Curve Curve
	// ExpCurve maps a tier index to the EXP the tier is worth. Nil means
	// StandardInfernalCurve.
	ExpCurve Curve
	// CriteriaKey is the counter the tiers are earned from.
	CriteriaKey string
	// Category groups related criteria for display.
	Category string
	// Title names the achievement, with a %s for the tier's Roman numeral.
	Title string
	// Description describes the tier, with a %d for its threshold.
	Description string
	// First describes a tier whose threshold is 1.
	First string
	// AvatarPath is the embedded art every tier is drawn from, or empty for
	// no avatar.
	AvatarPath string
	// MinTier and MaxTier bound the tier indexes to generate, inclusive.
	// Generated tiers are numbered from I regardless of MinTier.
	MinTier int64
	MaxTier int64
}

// Expand generates one Entry per tier in the template's range. Both curves
// are read at the tier index.
func (t *Template) Expand() []Entry {
	entries := make([]Entry, 0, t.MaxTier-t.MinTier+1)
	expCurve := t.expCurve()

	for index := t.MinTier; index <= t.MaxTier; index++ {
		tier := index - t.MinTier + 1
		threshold := t.Curve(index)

		description := fmt.Sprintf(t.Description, threshold)
		if threshold == 1 && t.First != "" {
			description = t.First
		}

		entries = append(entries, Entry{
			CriteriaKey: t.CriteriaKey,
			Name:        fmt.Sprintf(t.Title, roman(tier)),
			Description: description,
			AvatarPath:  t.AvatarPath,
			Tier:        tier,
			Threshold:   threshold,
			Exp:         expCurve(index),
		})
	}

	return entries
}

// expCurve returns the template's EXP curve, defaulting to
// StandardInfernalCurve.
func (t *Template) expCurve() Curve {
	if t.ExpCurve == nil {
		return StandardInfernalCurve
	}

	return t.ExpCurve
}

// romanNumerals maps numeral symbols to their values, largest first.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var romanNumerals = []struct {
	symbol string
	value  int64
}{
	{"M", 1000},
	{"CM", 900},
	{"D", 500},
	{"CD", 400},
	{"C", 100},
	{"XC", 90},
	{"L", 50},
	{"XL", 40},
	{"X", 10},
	{"IX", 9},
	{"V", 5},
	{"IV", 4},
	{"I", 1},
}

// roman renders a tier number as a Roman numeral, or "" below 1.
func roman(tier int64) string {
	if tier < 1 {
		return ""
	}

	var out strings.Builder

	remaining := tier

	for _, numeral := range romanNumerals {
		for remaining >= numeral.value {
			out.WriteString(numeral.symbol)

			remaining -= numeral.value
		}
	}

	return out.String()
}
