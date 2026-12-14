package cli

import (
	"strconv"
	"strings"
	"time"
)

// parseRFC3339Flag parses an RFC3339 CLI time bound. time.Parse accepts numeric
// offsets RFC3339 forbids (hour > 23 or minute > 59), which would silently
// shift the instant once the client converts it to UTC; keep the check in one
// place so every flag that parses a timestamp locally uses the same strict
// contract.
func parseRFC3339Flag(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || strings.HasSuffix(raw, "Z") {
		return t, err == nil
	}
	if len(raw) < len("-07:00") {
		return time.Time{}, false
	}
	hours, _ := strconv.Atoi(raw[len(raw)-5 : len(raw)-3])
	minutes, _ := strconv.Atoi(raw[len(raw)-2:])
	return t, hours <= 23 && minutes <= 59
}
