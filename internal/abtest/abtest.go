// Package abtest assigns subjects to experiment variants deterministically, so
// the same subject always sees the same variant and no sticky-session storage
// is required.
package abtest

import (
	"hash/fnv"
	"math"
	"sort"
	"strconv"
)

// Block is the recommendation block name used as the experiment "slot".
const ControlVariant = "control"

// Assign returns the variant for subject in experiment. It is stable across
// processes and restarts. Unknown splits fall back to an even distribution.
func Assign(subjectID, experimentID string, variants []string, split map[string]float64) string {
	if len(variants) == 0 {
		return ControlVariant
	}
	if len(variants) == 1 {
		return variants[0]
	}
	ordered := append([]string(nil), variants...)
	sort.Strings(ordered)

	bucket := Bucket(subjectID, experimentID) // 0..9999
	cumulative := 0.0
	last := ordered[len(ordered)-1]
	for _, v := range ordered {
		share := split[v]
		if share <= 0 {
			continue
		}
		cumulative += share
		if bucket < int(cumulative*10000) {
			return v
		}
	}
	return last
}

// Guardrail reports whether the variant is significantly worse than control on
// the supplied click-through rates (two-proportion z-test, alpha=0.05). A true
// result means "stop the experiment / roll back the variant".
func Guardrail(controlClicks, controlExposures, variantClicks, variantExposures int64) bool {
	if controlExposures == 0 || variantExposures == 0 {
		return false
	}
	p1 := float64(controlClicks) / float64(controlExposures)
	p2 := float64(variantClicks) / float64(variantExposures)
	pooled := float64(controlClicks+variantClicks) / float64(controlExposures+variantExposures)
	se := math.Sqrt(pooled * (1 - pooled) * (1/float64(controlExposures) + 1/float64(variantExposures)))
	if se == 0 {
		return false
	}
	z := (p2 - p1) / se
	// one-sided: variant must be worse by >1.645 sigma
	return z < -1.645
}

// Bucket maps (subject, experiment) to a stable 0..9999 bucket.
func Bucket(subjectID, experimentID string) int {
	h := fnv.New64a()
	_, _ = h.Write([]byte(subjectID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(experimentID))
	sum := h.Sum64()
	// Re-hash to spread the low bits.
	h2 := fnv.New64a()
	_, _ = h2.Write([]byte(strconv.FormatUint(sum, 10)))
	return int(h2.Sum64() % 10000)
}
