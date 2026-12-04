package mail

import (
	"testing"
	"time"
)

func TestAllowanceWarmupRampAndCap(t *testing.T) {
	cases := []struct{ day, cap, want int }{
		{1, 50, 5},
		{2, 50, 8},
		{3, 50, 11},
		{20, 50, 50},
		{1, 10, 5},
		{9, 10, 10},
		{0, 50, 5},
	}
	for _, c := range cases {
		if got := Allowance(c.day, c.cap); got != c.want {
			t.Errorf("Allowance(%d,%d) = %d, want %d", c.day, c.cap, got, c.want)
		}
	}
}

func TestCanSendWindowAndWeekend(t *testing.T) {
	loc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatal(err)
	}
	monday10 := time.Date(2026, 12, 7, 10, 0, 0, 0, loc) // Monday
	if !CanSend(monday10, "09:00-17:00", "22:00", "07:00", "UTC") {
		t.Fatal("Monday 10:00 should be inside the window")
	}
	if CanSend(monday10.Add(10*time.Hour), "09:00-17:00", "22:00", "07:00", "UTC") {
		t.Fatal("20:00 should be outside 09:00-17:00")
	}
	saturday := time.Date(2026, 12, 5, 10, 0, 0, 0, loc)
	if CanSend(saturday, "09:00-17:00", "22:00", "07:00", "UTC") {
		t.Fatal("weekends never send cold email")
	}
}

func TestQuietHoursCrossMidnight(t *testing.T) {
	loc, _ := time.LoadLocation("UTC")
	night := time.Date(2026, 12, 7, 23, 30, 0, 0, loc)
	if !QuietHours(night, "22:00", "07:00", "UTC") {
		t.Fatal("23:30 should be quiet")
	}
	day := time.Date(2026, 12, 7, 12, 0, 0, 0, loc)
	if QuietHours(day, "22:00", "07:00", "UTC") {
		t.Fatal("noon should not be quiet")
	}
}
