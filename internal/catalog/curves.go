package catalog

// Curve maps a zero-based tier index to the counter value that tier
// requires. The standard curves are built from powers of 2, 5 and 10.
type Curve func(tier int64) int64

// The factors the curves are built from.
const (
	twofold  = 2
	fivefold = 5
	tenfold  = 10
	// nudge is the extra factor the infernal curve applies to its second
	// tier.
	nudge = 3
	// tiersPerFactor is how many tiers each curve takes to apply another
	// factor of two or five.
	tiersPerFactor = 2
	// mediumHeadStart offsets the medium curve one factor above the hard
	// one.
	mediumHeadStart = 2
)

// StandardEasyCurve is 10^t: 1, 10, 100, 1000, ...
func StandardEasyCurve(tier int64) int64 {
	return pow(tenfold, tier)
}

// StandardMediumCurve is 2^((t+2)/2) * 5^((t+1)/2): 2, 10, 20, 100, 200,
// ...
func StandardMediumCurve(tier int64) int64 {
	return pow(twofold, (tier+mediumHeadStart)/tiersPerFactor) * pow(fivefold, (tier+1)/tiersPerFactor)
}

// StandardHardCurve is 2^(t/2) * 5^((t+1)/2): 1, 5, 10, 50, 100, ...
func StandardHardCurve(tier int64) int64 {
	return pow(twofold, tier/tiersPerFactor) * pow(fivefold, (tier+1)/tiersPerFactor)
}

// StandardInfernalCurve is 1, 3, 5, 10, 50, 100, 500, ...
func StandardInfernalCurve(tier int64) int64 {
	second := int64(1)
	if tier == 1 {
		second = nudge
	}

	return pow(twofold, max(0, (tier-1)/tiersPerFactor)) * second * pow(fivefold, tier/tiersPerFactor)
}

// Steps returns a Curve reading tier thresholds from an explicit list.
// Tiers past the end of the list repeat the last value.
func Steps(values ...int64) Curve {
	return func(tier int64) int64 {
		if tier < 0 {
			return values[0]
		}

		if tier >= int64(len(values)) {
			return values[len(values)-1]
		}

		return values[tier]
	}
}

// pow returns base**exponent for non-negative exponents.
func pow(base, exponent int64) int64 {
	result := int64(1)

	for range exponent {
		result *= base
	}

	return result
}
