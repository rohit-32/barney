package mail

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// WarmupDay is the 1-based day of a mailbox's warmup. Day 0 and future dates
// count as day 1.
func WarmupDay(started time.Time, now time.Time) int {
	if started.IsZero() {
		return 1
	}
	start := time.Date(started.Year(), started.Month(), started.Day(), 0, 0, 0, 0, started.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	day := int(today.Sub(start).Hours()/24) + 1
	if day < 1 {
		return 1
	}
	return day
}

// Allowance is the warmup ramp: day 1 sends 5, +3 per day, capped by the
// mailbox's daily cap.
func Allowance(warmupDay, cap int) int {
	if cap <= 0 {
		cap = 50
	}
	if warmupDay < 1 {
		warmupDay = 1
	}
	n := 5 + 3*(warmupDay-1)
	if n > cap {
		n = cap
	}
	if n < 0 {
		return 0
	}
	return n
}

// SendWindow is a local-time range like "09:00-17:00".
type SendWindow struct {
	Start, End int // minutes from midnight
}

// ParseWindow parses "09:00-17:00"; the fallback is 09:00-17:00.
func ParseWindow(s string) SendWindow {
	def := SendWindow{Start: 9 * 60, End: 17 * 60}
	parts := strings.Split(strings.TrimSpace(s), "-")
	if len(parts) != 2 {
		return def
	}
	start, ok1 := parseClock(parts[0])
	end, ok2 := parseClock(parts[1])
	if !ok1 || !ok2 {
		return def
	}
	return SendWindow{Start: start, End: end}
}

func parseClock(s string) (int, bool) {
	s = strings.TrimSpace(s)
	hm := strings.Split(s, ":")
	if len(hm) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(hm[0])
	m, err2 := strconv.Atoi(hm[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// Within reports whether now (in loc) is inside the send window.
func (w SendWindow) Within(now time.Time, loc *time.Location) bool {
	local := now.In(loc)
	minutes := local.Hour()*60 + local.Minute()
	if w.Start <= w.End {
		return minutes >= w.Start && minutes < w.End
	}
	return minutes >= w.Start || minutes < w.End // overnight window
}

// QuietHours reports whether now falls inside the global quiet window, which
// may cross midnight.
func QuietHours(now time.Time, start, end, timezone string) bool {
	loc, err := time.LoadLocation(timezone)
	if err != nil || timezone == "" {
		loc = time.UTC
	}
	s, ok1 := parseClock(start)
	e, ok2 := parseClock(end)
	if !ok1 || !ok2 || s == e {
		return false
	}
	return (SendWindow{Start: s, End: e}).Within(now, loc)
}

// CanSend combines pause-independent checks: window, quiet hours and a
// weekday. Saturday/Sunday never send cold email.
func CanSend(now time.Time, window, quietStart, quietEnd, timezone string) bool {
	loc, err := time.LoadLocation(timezone)
	if err != nil || timezone == "" {
		loc = time.UTC
	}
	local := now.In(loc)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false
	}
	if QuietHours(now, quietStart, quietEnd, timezone) {
		return false
	}
	return ParseWindow(window).Within(now, loc)
}

// DescribeWindow renders a window for logs.
func DescribeWindow(w SendWindow) string {
	return fmt.Sprintf("%02d:%02d-%02d:%02d", w.Start/60, w.Start%60, w.End/60, w.End%60)
}
