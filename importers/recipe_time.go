package importers

import (
	"regexp"
	"strconv"
	"strings"
)

var reRecipeDuration = regexp.MustCompile(`^P(?:(\d{1,5})D)?(?:T(?:(\d{1,5})H)?(?:(\d{1,5})M)?(?:(\d{1,5})S)?)?$`)

// recipeDurationSeconds returns -1 when the source did not publish a usable
// duration. A published zero is useful when one phase (such as cooking) is absent.
func recipeDurationSeconds(raw any) int64 {
	duration := strings.TrimSpace(extractFirstString(raw))
	parts := reRecipeDuration.FindStringSubmatch(duration)
	if parts == nil || duration == "P" || strings.HasSuffix(duration, "T") {
		return -1
	}
	var total int64
	for i, unit := range []int64{86400, 3600, 60, 1} {
		value, _ := strconv.ParseInt(parts[i+1], 10, 64)
		total += value * unit
	}
	return total
}

func recipeTimeMinutes(total, prep, cook int64) int {
	if total <= 0 && prep >= 0 && cook >= 0 {
		total = prep + cook
	}
	if total <= 0 {
		return 0
	}
	return int((total + 59) / 60)
}
