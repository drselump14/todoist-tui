package main

// The add panel, quickcal style: the entry, a card with what will be saved,
// a month with the due day marked, and what's already due that day.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	pBlue    = lipglossFg("33")
	pCyan    = lipglossFg("6")
	pGreen   = lipglossFg("2")
	pMagenta = lipglossFg("5")
	pYellow  = lipglossFg("3")
	pRed     = lipglossFg("1")
)

func panelBox(c string) lipgloss.Style {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(c)).Padding(0, 1)
}

// fitLines truncates every line to width w.
func fitLines(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, w, "…")
	}
	return strings.Join(lines, "\n")
}

// relDay is "today", "tomorrow", "in 3 days", "2 days ago".
func relDay(d, today time.Time) string {
	n := int(d.Sub(today).Hours() / 24)
	switch {
	case n == 0:
		return "today"
	case n == 1:
		return "tomorrow"
	case n == -1:
		return "yesterday"
	case n < 0:
		return fmt.Sprintf("%d days ago", -n)
	}
	return fmt.Sprintf("in %d days", n)
}

func (m *model) cardText(p addPlan, W int) (string, bool) {
	var b strings.Builder
	warn := false
	if p.Title != "" {
		b.WriteString(stHeader.Render(p.Title))
	} else {
		b.WriteString(stDim.Italic(true).Render("Untitled"))
		warn = true
	}
	b.WriteString("\n\n")
	today := day(m.now())
	w := p.When
	switch {
	case p.Source == srcAsking:
		b.WriteString("📅 " + stDim.Render("✨ asking aichat…") + "\n")
	case p.Source == srcTodoist && w.None():
		b.WriteString("📅 " + stDim.Render("Todoist parses it on save") + "\n")
	case w.Date.IsZero():
		b.WriteString("📅 " + stDim.Render("no date") + "\n")
	default:
		line := "📅 " + pCyan.Render(w.Date.Format("Mon, 02 Jan 2006")) + stDim.Render("  "+relDay(w.Date, today))
		if p.DefaultDue {
			line += stDim.Render(" (added in Today)")
		}
		if p.Source == srcTodoist {
			line += stDim.Render(" (guess; Todoist decides)")
		}
		b.WriteString(line + "\n")
	}
	if w.Min >= 0 {
		b.WriteString("🕒 " + pCyan.Render(fmt.Sprintf("%02d:%02d", w.Min/60, w.Min%60)) + "\n")
	}
	if w.Every != "" {
		b.WriteString("🔁 " + pYellow.Render(w.DueString()) + "\n")
	}
	s := p.Spec
	switch {
	case s.ProjectID != "":
		b.WriteString("📂 " + pMagenta.Render(m.projects[s.ProjectID].Name) + "\n")
	case s.Project != "":
		b.WriteString("📂 " + pRed.Render("#"+s.Project+": no such project") + stDim.Render(", goes to "+m.defaultProject()) + "\n")
		warn = true
	default:
		b.WriteString("📂 " + pMagenta.Render(m.defaultProject()) + "\n")
	}
	if len(s.Labels) > 0 {
		b.WriteString("🏷  " + stLabel.Render("@"+strings.Join(s.Labels, " @")) + "\n")
	}
	if s.Priority > 0 {
		b.WriteString("⚑  " + lipglossFg(prioColor[s.Priority]).Bold(true).Render(fmt.Sprintf("p%d", 5-s.Priority)) + "\n")
	}
	if s.Description != "" {
		b.WriteString("📝 " + stDim.Render(s.Description) + "\n")
	}
	switch p.Source {
	case srcAI:
		b.WriteString(pMagenta.Render("✨ parsed by aichat") + "\n")
	case srcTodoist:
		b.WriteString(pYellow.Render("⚠ "+p.Why) + "\n")
		warn = true
	}
	for _, n := range w.Notes {
		b.WriteString(pYellow.Bold(true).Render("⚠ "+n) + "\n")
	}
	return fitLines(strings.TrimRight(b.String(), "\n"), W-4), warn
}

// defaultProject is where a task without #project goes.
func (m *model) defaultProject() string {
	if m.view == viewProject {
		return m.projects[m.projID].Name
	}
	return "Inbox"
}

func (m *model) dueOn(d time.Time) []Task {
	var out []Task
	for _, t := range m.tasks {
		if t.Due != nil && t.Due.Day().Equal(d) {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ci, cj := out[i].Due.Clock(), out[j].Due.Clock()
		if (ci == "") != (cj == "") {
			return ci != "" // timed first
		}
		if ci != cj {
			return ci < cj
		}
		return out[i].Priority > out[j].Priority
	})
	return out
}

func (m *model) monthGrid(focus, today time.Time) string {
	busy := map[time.Time]bool{}
	for _, t := range m.tasks {
		if t.Due != nil {
			busy[t.Due.Day()] = true
		}
	}
	var b strings.Builder
	title := focus.Format("January 2006")
	b.WriteString(stHeader.Render(fmt.Sprintf("%-20s", strings.Repeat(" ", max(20-len(title), 0)/2)+title)) + "\n")
	b.WriteString(stDim.Render("Mo Tu We Th Fr Sa Su") + "\n")
	first := time.Date(focus.Year(), focus.Month(), 1, 0, 0, 0, 0, focus.Location())
	d := first.AddDate(0, 0, -((int(first.Weekday()) + 6) % 7)) // back to Monday
	for d.Month() == focus.Month() || d.Before(first) {
		for i := range 7 {
			st := lipgloss.NewStyle()
			switch {
			case d.Equal(focus):
				st = st.Bold(true).Reverse(true).Foreground(lipgloss.Color("6"))
			case d.Month() != focus.Month():
				st = stDim
			case d.Equal(today):
				st = st.Bold(true).Underline(true)
			case busy[d]:
				st = pYellow
			case i >= 5:
				st = pRed
			}
			b.WriteString(st.Render(fmt.Sprintf("%2d", d.Day())))
			if i < 6 {
				b.WriteString(" ")
			}
			d = d.AddDate(0, 0, 1)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// addPanel is the whole screen while adding.
func (m *model) addPanel() string {
	W := min(max(m.w-2, 46), 100)
	p := m.plan(strings.TrimSpace(m.input.Value()))

	label := stBar.Render("Add to " + m.viewName() + " ▸ ")
	in := m.input
	in.SetWidth(max(10, W-4-lipgloss.Width(label)-1))
	entry := panelBox("161").Width(W).Render(label + in.View())
	hint := fitLines(stDim.Render(" try: 'call bob fri 3pm #Work p1 @phone' · 'gym every mon 7pm' · '// notes' · 明日15時 歯医者"), W)

	var card string
	border := "4"
	if strings.TrimSpace(m.input.Value()) == "" {
		card = stDim.Render("Type a task above…\n\n\n\n")
	} else {
		var warn bool
		card, warn = m.cardText(p, W)
		if warn {
			border = "3"
		}
	}
	preview := panelBox(border).Width(W).Render(card)

	today := day(m.now())
	focus := today
	if !p.When.Date.IsZero() {
		focus = p.When.Date
	}
	month := panelBox("8").Render(m.monthGrid(focus, today))
	monthW := lipgloss.Width(month)
	innerH := lipgloss.Height(month) - 2
	fixed := lipgloss.Height(entry) + 1 + lipgloss.Height(preview) + lipgloss.Height(month) + 2
	innerH += min(max(m.h-fixed-2, 0), 12)

	due := m.dueOn(focus)
	var dl []string
	if len(due) == 0 {
		dl = append(dl, pGreen.Render("nothing due ✓"))
	}
	for _, t := range due {
		c := t.Due.Clock()
		if c == "" {
			c = "     "
		}
		box := lipglossFg(prioColor[max(1, t.Priority)]).Render("○")
		dl = append(dl, stDim.Render(c)+" "+box+" "+t.Content)
	}
	dayW := W - monthW
	for i := range dl {
		dl[i] = ansi.Truncate(dl[i], dayW-4, "…")
	}
	if len(dl) > innerH-1 {
		dl = append(dl[:innerH-2], stDim.Render(fmt.Sprintf("+%d more", len(dl)-innerH+2)))
	}
	head := stHeader.Render(focus.Format("Mon 02 Jan"))
	if n := len(due); n > 0 {
		head += stDim.Render(fmt.Sprintf("  %d due", n))
	}
	dayBox := panelBox("8").Width(dayW).Height(innerH + 2).Render(head + "\n" + strings.Join(dl, "\n"))

	keys := " enter add · esc cancel"
	if m.ai != nil {
		keys += " · ^a ask AI"
	}
	status := ""
	if m.err != "" {
		status = stErr.Render(" " + ansi.Truncate(m.err, W-2, "…"))
	}
	ui := lipgloss.JoinVertical(lipgloss.Left, entry, hint, preview,
		lipgloss.JoinHorizontal(lipgloss.Top, month, dayBox), status, stFooter.Render(keys))
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, ui)
}
