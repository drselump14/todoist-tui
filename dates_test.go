package main

import (
	"testing"
	"time"
)

func TestParseWhen(t *testing.T) {
	now := time.Date(2026, 12, 8, 19, 0, 0, 0, time.Local) // Tue 19:00
	d := func(m time.Month, dd int) string {
		return time.Date(2026, m, dd, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	}
	cases := []struct {
		in, title, date string
		min             int
		every           string
	}{
		{"call bob fri 3pm", "call bob", d(12, 11), 15 * 60, ""},
		{"pay rent tomorrow", "pay rent", d(12, 9), -1, ""},
		{"dentist on dec 24 at 10:30", "dentist", d(12, 24), 10*60 + 30, ""},
		{"renew passport 3 jan", "renew passport", "2027-01-03", -1, ""},
		{"standup 9am", "standup", d(12, 9), 9 * 60, ""}, // past today → tomorrow
		{"review at 3", "review", d(12, 9), 15 * 60, ""}, // bare 3 is 15:00, past → tomorrow
		{"gym every monday 7pm", "gym", d(12, 14), 19 * 60, "every monday"},
		{"water plants every day", "water plants", d(12, 8), -1, "every day"},
		{"report weekly", "report", d(12, 8), -1, "every week"},
		{"call mom in 2 hours", "call mom", d(12, 8), 21 * 60, ""},
		{"book flights next week", "book flights", d(12, 14), -1, ""},
		{"trip planning in 3 days", "trip planning", d(12, 11), -1, ""},
		{"invoice by the 15th", "invoice", d(12, 15), -1, ""},
		{"read tonight", "read", d(12, 8), 20 * 60, ""},
		{"next steps doc", "next steps doc", "", -1, ""},
		{"buy 2 apples", "buy 2 apples", "", -1, ""},
		{"meet 3 people at 3 pm", "meet 3 people", d(12, 9), 15 * 60, ""},
		{"rent 12/1", "rent", "2027-12-01", -1, ""},
	}
	for _, c := range cases {
		title, w := parseWhen(c.in, now)
		got := ""
		if !w.Date.IsZero() {
			got = w.Date.Format("2006-01-02")
		}
		if title != c.title || got != c.date || w.Min != c.min || w.Every != c.every {
			t.Errorf("%q → %q %s %d %q; want %q %s %d %q", c.in, title, got, w.Min, w.Every, c.title, c.date, c.min, c.every)
		}
	}
	if _, w := parseWhen("gym every mon starting", now); w.DueString() != "every mon" {
		t.Errorf("due string: %q", w.DueString())
	}
	if _, w := parseWhen("gym every monday 7pm jan 5", now); w.Every != "every monday starting 2027-01-05" || w.DueString() != "every monday at 19:00 starting 2027-01-05" {
		t.Errorf("recurrence with a start: %q", w.DueString())
	}
}
