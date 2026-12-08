package main

// A local parser for the date words of a task, so the add panel can show
// the due date while you type and save exactly what it showed. Conventions
// follow quickcal: 12/5 is month/day, a bare "at 3" is 15:00, a weekday is
// the next one (today counts), dates already past roll to next year.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// When is the due part of a task. Min is minutes since midnight, -1 = none.
type When struct {
	Date  time.Time // zero = no date
	Min   int
	Every string // English Todoist recurrence ("every monday"), "" = none
	Notes []string
}

func (w When) None() bool { return w.Date.IsZero() && w.Every == "" }

// DueString is the recurrence as Todoist reads it, with time and start.
func (w When) DueString() string {
	if w.Every == "" {
		return ""
	}
	s, start, _ := strings.Cut(w.Every, " starting ")
	if w.Min >= 0 {
		s += fmt.Sprintf(" at %02d:%02d", w.Min/60, w.Min%60)
	}
	if start != "" {
		s += " starting " + start
	}
	return s
}

const (
	wdP  = `(?:mon(?:day)?|tues?(?:day)?|wed(?:s|nesday)?|thu(?:rs?)?(?:day)?|fri(?:day)?|sat(?:urday)?|sun(?:day)?)`
	monP = `(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`
	ordP = `(?:st|nd|rd|th)?`
	numP = `(?:\d+|a|an|one|two|three|four|five|six|seven|eight|nine|ten)`
	// a time that can't be anything else: am/pm, a colon, or named
	tStrong = `(?:\d{1,2}(?::\d{2})?\s*(?:am|pm|a|p)\b|\d{1,2}:\d{2}|noon|midnight)`
)

var dateP = `(?:` + strings.Join([]string{
	`\d{4}-\d{1,2}-\d{1,2}`,
	`\d{1,2}/\d{1,2}(?:/\d{2,4})?`,
	`\d{1,2}` + ordP + `\s+(?:of\s+)?` + monP + `(?:,?\s+\d{4})?`,
	monP + `\.?\s+\d{1,2}` + ordP + `(?:,?\s+\d{4})?`,
	`day\s+after\s+tomorrow`,
	`today|tod|tonight|tomorrow|tmrw?|tomorow`,
	`(?:next|this)\s+` + wdP,
	wdP,
	`next\s+week|next\s+month|(?:this\s+)?weekend`,
	`in\s+` + numP + `\s+(?:days?|weeks?|months?|years?)`,
	`(?:on\s+)?the\s+\d{1,2}(?:st|nd|rd|th)`,
}, "|") + `)`

func rx(p string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + p) }

var (
	reEvery = rx(`\b(?:every\s+(?:other\s+|\d+\s+)?(?:` +
		`(?:` + wdP + `s?)(?:\s*(?:,|and)\s*` + wdP + `s?)*` +
		`|days?|weekdays?|workdays?|weeks?|months?|years?|morning|evening|night)` +
		`|daily|weekly|monthly|yearly|annually)\b`)
	reRel    = rx(`\bin\s+(` + numP + `)\s+(hours?|hrs?|minutes?|mins?)\b`)
	reTime   = rx(`(?:^|\s)(?:at\s+)?(` + tStrong + `)`)
	reBareAt = rx(`\bat\s+(\d{1,2})\b`)
	reAfter  = rx(`^(?:[/:.-]|\s+(?:days?|weeks?|months?|hours?|hrs?|mins?|minutes?|people|pax)\b)`)
	reDateW  = rx(`(?:\b(?:on|by|due)\s+)?\b(` + dateP + `)\b`)
	reFuzzy  = rx(`\b(?:in\s+the\s+|this\s+)?(morning|afternoon|evening|tonight)\b`)
	reTrim   = rx(`^(?:on|at|by|due|from|to|-|,)\s+|\s+(?:on|at|by|due|from|to|for|-|,)$`)
	reClock  = rx(`^(\d{1,2})(?::(\d{2}))?\s*(am|pm|a|p)?$`)

	reISO    = rx(`^(\d{4})-(\d{1,2})-(\d{1,2})$`)
	reMDY    = rx(`^(\d{1,2})/(\d{1,2})(?:/(\d{2,4}))?$`)
	reDMon   = rx(`^(\d{1,2})` + ordP + ` (?:of )?(` + monP + `)(?:,? (\d{4}))?$`)
	reMonD   = rx(`^(` + monP + `)\.? (\d{1,2})` + ordP + `(?:,? (\d{4}))?$`)
	reRelWd  = rx(`^(next|this) (` + wdP + `)$`)
	reInN    = rx(`^in (\w+) (day|week|month|year)s?$`)
	reTheNth = rx(`^(?:on )?the (\d{1,2})(?:st|nd|rd|th)$`)
	reWd     = rx(`^(` + wdP + `)s?$`)
)

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

var months = map[string]time.Month{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var numWords = map[string]int{"a": 1, "an": 1, "one": 1, "two": 2, "three": 3, "four": 4,
	"five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10}

var fuzzyTimes = map[string]int{"morning": 9 * 60, "afternoon": 14 * 60, "evening": 19 * 60, "tonight": 20 * 60}

func num(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return numWords[strings.ToLower(s)]
}

func weekday(s string) (time.Weekday, bool) {
	s = strings.ToLower(s)
	if len(s) < 3 {
		return 0, false
	}
	wd, ok := weekdays[s[:3]]
	return wd, ok
}

func month(s string) time.Month { return months[strings.ToLower(s)[:3]] }

// nextWeekday is the first wd from today (today counts when incl).
func nextWeekday(today time.Time, wd time.Weekday, incl bool) time.Time {
	n := (int(wd) - int(today.Weekday()) + 7) % 7
	if n == 0 && !incl {
		n = 7
	}
	return today.AddDate(0, 0, n)
}

func addMonths(d time.Time, n int) time.Time {
	first := time.Date(d.Year(), d.Month()+time.Month(n), 1, 0, 0, 0, 0, d.Location())
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(d.Day(), last)-1)
}

func mkDate(y int, m time.Month, d int, loc *time.Location) (time.Time, bool) {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	return t, t.Month() == m && t.Day() == d
}

// future moves a date without a year that already passed to next year.
func future(d, today time.Time, explicitYear bool) time.Time {
	if !explicitYear && d.Before(today) {
		return d.AddDate(1, 0, 0)
	}
	return d
}

// parseDate reads one date phrase.
func parseDate(phrase string, today time.Time) (time.Time, bool) {
	p := strings.TrimRight(strings.Join(strings.Fields(strings.ToLower(phrase)), " "), ".")
	p = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(p, "on "), "by "), "due ")
	loc := today.Location()
	year := func(s string) (int, bool) {
		if s == "" {
			return today.Year(), false
		}
		y := num(s)
		if y < 100 {
			y += 2000
		}
		return y, true
	}
	if m := reISO.FindStringSubmatch(p); m != nil {
		return mkDate(num(m[1]), time.Month(num(m[2])), num(m[3]), loc)
	}
	if m := reMDY.FindStringSubmatch(p); m != nil {
		y, ex := year(m[3])
		d, ok := mkDate(y, time.Month(num(m[1])), num(m[2]), loc)
		return future(d, today, ex), ok
	}
	if m := reDMon.FindStringSubmatch(p); m != nil {
		y, ex := year(m[3])
		d, ok := mkDate(y, month(m[2]), num(m[1]), loc)
		return future(d, today, ex), ok
	}
	if m := reMonD.FindStringSubmatch(p); m != nil {
		y, ex := year(m[3])
		d, ok := mkDate(y, month(m[1]), num(m[2]), loc)
		return future(d, today, ex), ok
	}
	switch p {
	case "day after tomorrow":
		return today.AddDate(0, 0, 2), true
	case "today", "tod", "tonight":
		return today, true
	case "tomorrow", "tmr", "tmrw", "tomorow":
		return today.AddDate(0, 0, 1), true
	case "next week":
		return nextWeekday(today, time.Monday, false), true
	case "next month":
		return addMonths(today.AddDate(0, 0, 1-today.Day()), 1), true
	case "weekend", "this weekend":
		return nextWeekday(today, time.Saturday, true), true
	}
	if m := reRelWd.FindStringSubmatch(p); m != nil {
		wd, _ := weekday(m[2])
		return nextWeekday(today, wd, m[1] == "this"), true
	}
	if wd, ok := weekday(p); ok && reWd.MatchString(p) {
		return nextWeekday(today, wd, true), true
	}
	if m := reInN.FindStringSubmatch(p); m != nil {
		n := num(m[1])
		switch m[2] {
		case "day":
			return today.AddDate(0, 0, n), true
		case "week":
			return today.AddDate(0, 0, 7*n), true
		case "month":
			return addMonths(today, n), true
		default:
			return today.AddDate(n, 0, 0), true
		}
	}
	if m := reTheNth.FindStringSubmatch(p); m != nil {
		d, ok := mkDate(today.Year(), today.Month(), num(m[1]), loc)
		if ok && d.Before(today) {
			d = addMonths(d, 1)
		}
		return d, ok
	}
	return time.Time{}, false
}

// parseClock reads one time ("3pm", "15:30", "noon"); a bare 1–7 is pm.
func parseClock(tok string) (int, bool) {
	t := strings.ToLower(strings.TrimSpace(tok))
	switch t {
	case "noon":
		return 12 * 60, true
	case "midnight":
		return 0, true
	}
	m := reClock.FindStringSubmatch(t)
	if m == nil {
		return 0, false
	}
	h, mi := num(m[1]), num(m[2])
	if mer := m[3]; mer != "" {
		if h < 1 || h > 12 {
			return 0, false
		}
		h %= 12
		if mer[0] == 'p' {
			h += 12
		}
	} else if m[2] == "" && h >= 1 && h <= 7 {
		h += 12
	}
	if h > 23 || mi > 59 {
		return 0, false
	}
	return h*60 + mi, true
}

// firstOccurrence is the first day a recurrence lands on, from today.
func firstOccurrence(every string, today time.Time) time.Time {
	f := strings.Fields(strings.ToLower(every))
	for _, w := range f {
		if wd, ok := weekday(w); ok && reWd.MatchString(w) {
			best := nextWeekday(today, wd, true)
			for _, w2 := range f {
				if wd2, ok := weekday(w2); ok && reWd.MatchString(w2) {
					if d := nextWeekday(today, wd2, true); d.Before(best) {
						best = d
					}
				}
			}
			return best
		}
	}
	if strings.Contains(every, "weekday") || strings.Contains(every, "workday") {
		for d := today; ; d = d.AddDate(0, 0, 1) {
			if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
				return d
			}
		}
	}
	return today
}

// span is text with matched parts blanked out as they're taken.
type span struct{ s string }

func (t *span) take(r *regexp.Regexp) []string {
	idx := r.FindStringSubmatchIndex(t.s)
	if idx == nil {
		return nil
	}
	m := make([]string, len(idx)/2)
	for i := range m {
		if idx[2*i] >= 0 {
			m[i] = t.s[idx[2*i]:idx[2*i+1]]
		}
	}
	t.s = t.s[:idx[0]] + strings.Repeat(" ", idx[1]-idx[0]) + t.s[idx[1]:]
	return m
}

// parseWhen pulls the due date out of a task's text and returns the title
// that is left.
func parseWhen(text string, now time.Time) (string, When) {
	today := day(now)
	w := When{Min: -1}
	t := &span{" " + text + " "}

	if m := t.take(reEvery); m != nil {
		e := strings.ToLower(strings.Join(strings.Fields(m[0]), " "))
		if !strings.HasPrefix(e, "every") {
			e = map[string]string{"daily": "every day", "weekly": "every week", "monthly": "every month",
				"yearly": "every year", "annually": "every year"}[e]
		}
		w.Every = e
		switch {
		case strings.HasSuffix(e, "morning"):
			w.Every, w.Min = "every day", fuzzyTimes["morning"]
		case strings.HasSuffix(e, "evening"):
			w.Every, w.Min = "every day", fuzzyTimes["evening"]
		case strings.HasSuffix(e, "night"):
			w.Every, w.Min = "every day", fuzzyTimes["tonight"]
		}
	}

	if m := t.take(reRel); m != nil {
		d := time.Duration(num(m[1])) * time.Minute
		if strings.HasPrefix(strings.ToLower(m[2]), "h") {
			d *= 60
		}
		at := now.Add(d).Truncate(time.Minute)
		w.Date, w.Min = day(at), at.Hour()*60+at.Minute()
	}

	if w.Min < 0 {
		for _, idx := range reTime.FindAllStringSubmatchIndex(t.s, -1) {
			if mi, ok := parseClock(t.s[idx[2]:idx[3]]); ok {
				w.Min = mi
				t.s = t.s[:idx[0]] + strings.Repeat(" ", idx[1]-idx[0]) + t.s[idx[1]:]
				break
			}
		}
	}
	if w.Min < 0 { // "at 3", but not "at 3 people" / "at 3/4"
		for _, idx := range reBareAt.FindAllStringSubmatchIndex(t.s, -1) {
			if reAfter.MatchString(t.s[idx[1]:]) {
				continue
			}
			if mi, ok := parseClock(t.s[idx[2]:idx[3]]); ok {
				w.Min = mi
				t.s = t.s[:idx[0]] + strings.Repeat(" ", idx[1]-idx[0]) + t.s[idx[1]:]
				break
			}
		}
	}

	if w.Date.IsZero() {
		for _, idx := range reDateW.FindAllStringSubmatchIndex(t.s, -1) {
			if d, ok := parseDate(t.s[idx[2]:idx[3]], today); ok {
				if strings.EqualFold(t.s[idx[2]:idx[3]], "tonight") && w.Min < 0 {
					w.Min = fuzzyTimes["tonight"]
				}
				w.Date = d
				t.s = t.s[:idx[0]] + strings.Repeat(" ", idx[1]-idx[0]) + t.s[idx[1]:]
				break
			}
		}
	}

	if w.Min < 0 {
		if m := t.take(reFuzzy); m != nil {
			k := strings.ToLower(m[1])
			w.Min = fuzzyTimes[k]
		}
	}

	switch {
	case w.Every != "" && !w.Date.IsZero():
		w.Every += " starting " + w.Date.Format("2006-01-02")
	case w.Every != "":
		w.Date = firstOccurrence(w.Every, today)
		if w.Min >= 0 && w.Date.Equal(today) && today.Add(time.Duration(w.Min)*time.Minute).Before(now) {
			w.Date = w.Date.AddDate(0, 0, 1) // Todoist skips a time already past
		}
	case w.Date.IsZero() && w.Min >= 0:
		w.Date = today
		if today.Add(time.Duration(w.Min) * time.Minute).Before(now) {
			w.Date = today.AddDate(0, 0, 1)
			w.Notes = append(w.Notes, "time already passed today → tomorrow")
		}
	}

	title := strings.Join(strings.Fields(t.s), " ")
	for {
		trimmed := strings.Trim(reTrim.ReplaceAllString(title, ""), " ,-")
		if trimmed == title {
			break
		}
		title = trimmed
	}
	return title, w
}
