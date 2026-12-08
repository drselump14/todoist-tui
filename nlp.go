package main

// Natural-language add, quickcal style: a live preview of what the quick-add
// text means, and an aichat fallback for text Todoist's parser can't read
// (Japanese, Indonesian, …).
//
//	TODOIST_TUI_AI=off        disable the AI fallback
//	TODOIST_TUI_AI_MODEL=...  aichat model (default: aichat's own default)
//
// English text still goes to Todoist's quick add, which parses it on the
// server. Text the AI parsed is added with explicit fields instead.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
)

func lipglossFg(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }

const aiDebounce = 700 * time.Millisecond

// addSpec is quick-add text split into what is parsed locally (project,
// labels, priority, description) and the rest (title and date words).
type addSpec struct {
	Rest        string
	Project     string // as typed, without '#'
	ProjectID   string // "" when unknown
	Labels      []string
	Priority    int // Todoist's scale: 4 is p1; 0 = not given
	Description string
}

var (
	reProj  = regexp.MustCompile(`(^|\s)#(\S+)`)
	reLabel = regexp.MustCompile(`(^|\s)@(\S+)`)
	rePrio  = regexp.MustCompile(`(?i)(^|\s)p([1-4])(\s|$)`)
	reSpace = regexp.MustCompile(`\s+`)
	// Indonesian date/time words Todoist doesn't know
	reIDWords = regexp.MustCompile(`(?i)\b(besok|lusa|nanti|pagi|siang|sore|malam|jam|pukul|minggu|depan|senin|selasa|rabu|kamis|jumat|sabtu|hari|bulan|tanggal|tgl)\b`)
)

// splitAdd pulls #project, @labels, pN and "// description" out of text.
func splitAdd(text string, projects []Project) addSpec {
	var s addSpec
	if i := strings.Index(text, "//"); i >= 0 {
		s.Description = strings.TrimSpace(text[i+2:])
		text = text[:i]
	}
	if m := reProj.FindStringSubmatch(text); m != nil {
		s.Project = m[2]
		s.ProjectID = findProject(m[2], projects)
		text = strings.Replace(text, m[0], m[1], 1)
	}
	for _, m := range reLabel.FindAllStringSubmatch(text, -1) {
		s.Labels = append(s.Labels, m[2])
	}
	text = reLabel.ReplaceAllString(text, "$1")
	if m := rePrio.FindStringSubmatch(text); m != nil {
		s.Priority = 5 - int(m[2][0]-'0')
		text = strings.Replace(text, m[0], m[1]+m[3], 1)
	}
	s.Rest = strings.TrimSpace(reSpace.ReplaceAllString(text, " "))
	return s
}

// findProject matches a #name like Todoist: exact (case and '_' for spaces
// ignored), then prefix.
func findProject(name string, projects []Project) string {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "_", " ")) }
	q := norm(name)
	for _, p := range projects {
		if norm(p.Name) == q {
			return p.ID
		}
	}
	for _, p := range projects {
		if strings.HasPrefix(norm(p.Name), q) {
			return p.ID
		}
	}
	return ""
}

// needsAI says Todoist's English parser would likely miss the date.
func needsAI(rest string) bool {
	for _, r := range rest {
		if r > unicode.MaxASCII && unicode.IsLetter(r) {
			return true
		}
	}
	return reIDWords.MatchString(rest)
}

// aiResult is the AI's reading of the title and date words.
type aiResult struct {
	Content string  `json:"content"`
	Date    *string `json:"date"`  // YYYY-MM-DD
	Time    *string `json:"time"`  // HH:MM
	Every   *string `json:"every"` // English Todoist recurrence: "every monday at 19:00"
}

// AIFunc parses text with an AI (aichat, or a fake in tests).
type AIFunc func(text string, now time.Time) (*aiResult, error)

func aiFromEnv() AIFunc {
	if strings.EqualFold(os.Getenv("TODOIST_TUI_AI"), "off") {
		return nil
	}
	if _, err := exec.LookPath("aichat"); err != nil {
		return nil
	}
	return aichatParse
}

func aiPrompt(text string, now time.Time) string {
	return fmt.Sprintf(`Now: %s (%s), timezone %s. Weeks start Monday.
Extract ONE to-do task from the text below. Reply with ONLY minified JSON, no prose, no code fence:
{"content":string,"date":"YYYY-MM-DD"|null,"time":"HH:MM"|null,"every":string|null}
Rules: content = the task itself, original language, without date/time words; 24h times;
date null = no due date; dates in the past mean the next occurrence;
every = only for repeating tasks, an English Todoist recurrence such as "every monday at 19:00" or "every day", else null.
Text: %s`, now.Format("2006-01-02 15:04"), now.Format("Monday"), now.Location(), text)
}

// extractJSON takes the outermost {...}, tolerating fences or chatter.
func extractJSON(out string) (*aiResult, error) {
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if i < 0 || j < i {
		return nil, fmt.Errorf("no JSON in reply: %.60q", out)
	}
	var r aiResult
	if err := json.Unmarshal([]byte(out[i:j+1]), &r); err != nil {
		return nil, fmt.Errorf("bad JSON: %v", err)
	}
	if strings.TrimSpace(r.Content) == "" {
		return nil, fmt.Errorf("AI gave no task text")
	}
	if r.Date != nil {
		if _, err := time.Parse("2006-01-02", *r.Date); err != nil {
			return nil, fmt.Errorf("AI gave bad date %q", *r.Date)
		}
	}
	if r.Time != nil {
		if _, err := time.Parse("15:04", *r.Time); err != nil {
			r.Time = nil
		}
	}
	return &r, nil
}

func aichatParse(text string, now time.Time) (*aiResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	args := []string{"-S"}
	if m := os.Getenv("TODOIST_TUI_AI_MODEL"); m != "" {
		args = append(args, "-m", m)
	}
	args = append(args, aiPrompt(text, now))
	out, err := exec.CommandContext(ctx, "aichat", args...).CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return nil, fmt.Errorf("aichat: %s", lines[0])
	}
	return extractJSON(string(out))
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// aiWhen is the AI's due as a When.
func aiWhen(r *aiResult) When {
	w := When{Min: -1, Every: str(r.Every)}
	if d, err := time.ParseInLocation("2006-01-02", str(r.Date), time.Local); err == nil {
		w.Date = d
	}
	if t, err := time.Parse("15:04", str(r.Time)); err == nil {
		w.Min = t.Hour()*60 + t.Minute()
	}
	if w.Every != "" { // the AI already put the time in the recurrence
		w.Min = -1
	}
	return w
}

// Where a plan's due date comes from.
const (
	srcLocal   = "local"   // parsed here
	srcAI      = "ai"      // parsed by aichat
	srcAsking  = "asking"  // aichat still out
	srcTodoist = "todoist" // sent as typed; Todoist's quick add parses it
)

// addPlan is what an add will save: the panel shows it, enter saves it.
type addPlan struct {
	Spec       addSpec
	Title      string
	When       When
	Source     string
	DefaultDue bool   // due today because it was added in Today
	Why        string // why it goes to Todoist as typed, or the AI's error
}

// quick-add syntax this parser doesn't do: /section, +assignee, !reminder, {deadline}
var reQuickOnly = regexp.MustCompile(`(^|\s)([/+!][^/\s]|\{)`)

// plan reads the add text the way enter will save it.
func (m *model) plan(v string) addPlan {
	p := addPlan{Spec: splitAdd(v, m.projList)}
	p.Title = p.Spec.Rest
	rest := p.Spec.Rest
	switch {
	case reQuickOnly.MatchString(strings.ReplaceAll(v, "//", "  ")):
		p.Source, p.Why = srcTodoist, "section, assignee, reminder or deadline: Todoist parses it"
		_, p.When = parseWhen(rest, m.now())
		return p
	case rest != "" && (m.aiForce || needsAI(rest)) && m.ai != nil:
		if r, ok := m.aiCache[rest]; ok {
			p.Source, p.Title, p.When = srcAI, strings.TrimSpace(r.Content), aiWhen(r)
		} else if m.aiState == "waiting" || m.aiState == "asking" || m.aiState == "" {
			p.Source = srcAsking
			p.When = When{Min: -1}
		} else {
			p.Source, p.Why = srcTodoist, "AI: "+m.aiState
			p.When = When{Min: -1}
			return p
		}
	case rest != "" && needsAI(rest):
		p.Source, p.Why = srcTodoist, "no aichat: Todoist reads it as typed"
		p.When = When{Min: -1}
		return p
	default:
		p.Source = srcLocal
		p.Title, p.When = parseWhen(rest, m.now())
		if p.When.None() && hasDate.MatchString(rest) && !reQuickWordsOK.MatchString(rest) {
			p.Source, p.Why = srcTodoist, "date words not understood here: Todoist parses them"
			return p
		}
	}
	if p.When.None() && m.view == viewToday {
		p.When.Date, p.DefaultDue = day(m.now()), true
	}
	return p
}

// hasDate words that are fine to leave in a title ("next steps").
var reQuickWordsOK = regexp.MustCompile(`(?i)^[^\d]*\bnext\b[^\d]*$`)

// fields is the POST /tasks body; defProject is used when no #project.
func (p addPlan) fields(defProject string) map[string]any {
	f := map[string]any{"content": p.Title}
	w := p.When
	switch {
	case w.Every != "":
		f["due_string"], f["due_lang"] = w.DueString(), "en"
	case !w.Date.IsZero() && w.Min >= 0:
		f["due_datetime"] = w.Date.Add(time.Duration(w.Min) * time.Minute).UTC().Format(time.RFC3339)
	case !w.Date.IsZero():
		f["due_date"] = w.Date.Format("2006-01-02")
	}
	s := p.Spec
	if s.ProjectID != "" {
		f["project_id"] = s.ProjectID
	} else if defProject != "" {
		f["project_id"] = defProject
	}
	if len(s.Labels) > 0 {
		f["labels"] = s.Labels
	}
	if s.Priority > 0 {
		f["priority"] = s.Priority
	}
	if s.Description != "" {
		f["description"] = s.Description
	}
	return f
}

// addedWhat says what Todoist made of an added task, for the status line.
func (m *model) addedWhat(t Task) string {
	parts := []string{"added " + short(t.Content)}
	if t.Due != nil {
		d, _ := m.dueLabel(t.Due)
		if t.Due.Recurring {
			d = "↻ " + t.Due.String
		}
		if d != "" {
			parts = append(parts, d)
		}
	}
	if p, ok := m.projects[t.ProjectID]; ok && !p.Inbox {
		parts = append(parts, "#"+p.Name)
	}
	for _, l := range t.Labels {
		parts = append(parts, "@"+l)
	}
	if t.Priority > 1 {
		parts = append(parts, fmt.Sprintf("p%d", 5-t.Priority))
	}
	return strings.Join(parts, " · ")
}
