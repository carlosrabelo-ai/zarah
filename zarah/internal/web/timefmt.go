package web

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"
)

type formattedTime struct {
	Display string
	ISO     string
	Title   string
}

func formatUTCOffset(offsetSec int) string {
	sign := "+"
	if offsetSec < 0 {
		sign = "-"
		offsetSec = -offsetSec
	}
	hours := offsetSec / 3600
	mins := (offsetSec % 3600) / 60
	return fmt.Sprintf("%s%02d:%02d", sign, hours, mins)
}

func locationLabel(loc *time.Location, now time.Time) string {
	if loc == nil {
		loc = time.Local
	}
	if now.IsZero() {
		now = time.Now()
	}
	localNow := now.In(loc)
	abbr, off := localNow.Zone()
	offsetStr := formatUTCOffset(off)
	name := loc.String()
	if name == "Local" {
		if abbr != "" && abbr != "Local" {
			return fmt.Sprintf("Local · %s (%s)", abbr, offsetStr)
		}
		return fmt.Sprintf("Local (%s)", offsetStr)
	}
	return fmt.Sprintf("%s (%s)", name, offsetStr)
}

func formatTimeValue(t time.Time, loc *time.Location, includeSeconds bool) formattedTime {
	if t.IsZero() {
		return formattedTime{Display: "—"}
	}
	if loc == nil {
		loc = time.Local
	}
	lt := t.In(loc)
	abbr, off := lt.Zone()
	offsetStr := formatUTCOffset(off)
	zoneToken := abbr
	if zoneToken == "" {
		zoneToken = offsetStr
	}
	layout := "2006-01-02 15:04"
	if includeSeconds {
		layout = "2006-01-02 15:04:05"
	}
	utcISO := t.UTC().Format(time.RFC3339)
	return formattedTime{
		Display: lt.Format(layout) + " " + zoneToken,
		ISO:     utcISO,
		Title:   fmt.Sprintf("%s %s (UTC: %s)", lt.Format("2006-01-02 15:04:05"), offsetStr, utcISO),
	}
}

func formatRFC3339(raw string, loc *time.Location, includeSeconds bool) formattedTime {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return formattedTime{Display: "—"}
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return formatTimeValue(t, loc, includeSeconds)
	}
	if t, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return formatTimeValue(t, loc, includeSeconds)
	}
	return formattedTime{
		Display: trimmed,
		Title:   trimmed,
	}
}

func badgeClass(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "decision":
		return "decision"
	case "wip":
		return "wip"
	case "next":
		return "next"
	case "dead_end", "failed":
		return "failed"
	case "retract":
		return "retract"
	case "active":
		return "active"
	case "global":
		return "global"
	case "superseded":
		return "superseded"
	case "retracted":
		return "retracted"
	case "expired":
		return "expired"
	default:
		return "neutral"
	}
}
