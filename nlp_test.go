package main

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestSplitAdd(t *testing.T) {
	ps := []Project{{ID: "w", Name: "Work"}, {ID: "h", Name: "Home Stuff"}}
	s := splitAdd("call bob fri 3pm #work p1 @phone @calls // ask about lease", ps)
	want := addSpec{Rest: "call bob fri 3pm", Project: "work", ProjectID: "w",
		Labels: []string{"phone", "calls"}, Priority: 4, Description: "ask about lease"}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("got %+v\nwant %+v", s, want)
	}
	if s := splitAdd("fix #home_stuff sink", ps); s.ProjectID != "h" || s.Rest != "fix sink" {
		t.Fatalf("underscore for space: %+v", s)
	}
	if s := splitAdd("buy p100 cable #nope", ps); s.Priority != 0 || s.ProjectID != "" || s.Project != "nope" {
		t.Fatalf("p100 is no priority, unknown project kept: %+v", s)
	}
}

func TestNeedsAI(t *testing.T) {
	for in, want := range map[string]bool{
		"call bob fri 3pm":       false,
		"明日15時 歯医者":              true,
		"rapat besok jam 10":     true,
		"café with ana tomorrow": true,
	} {
		if got := needsAI(in); got != want {
			t.Errorf("needsAI(%q) = %v", in, got)
		}
	}
}

func TestExtractJSON(t *testing.T) {
	r, err := extractJSON("```json\n{\"content\":\"歯医者\",\"date\":\"2026-12-07\",\"time\":\"15:00\",\"every\":null}\n```")
	if err != nil || r.Content != "歯医者" || str(r.Date) != "2026-12-07" || str(r.Time) != "15:00" {
		t.Fatalf("%v %+v", err, r)
	}
	for _, bad := range []string{"nope", `{"content":""}`, `{"content":"x","date":"tmrw"}`} {
		if _, err := extractJSON(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func sp(s string) *string { return &s }

func TestFields(t *testing.T) {
	s := addSpec{ProjectID: "w", Labels: []string{"x"}, Priority: 4, Description: "d"}
	p := addPlan{Spec: s, Title: "歯医者", When: aiWhen(&aiResult{Content: "歯医者", Date: sp("2026-12-07"), Time: sp("15:00")})}
	f := p.fields("p")
	wantDT := time.Date(2026, 12, 7, 15, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	if f["due_datetime"] != wantDT || f["project_id"] != "w" || f["priority"] != 4 || f["description"] != "d" || f["content"] != "歯医者" {
		t.Fatalf("timed: %v", f)
	}
	p = addPlan{Title: "c", When: aiWhen(&aiResult{Content: "c", Every: sp("every monday at 19:00"), Time: sp("19:00")})}
	if f = p.fields("p"); f["due_string"] != "every monday at 19:00" || f["due_lang"] != "en" || f["project_id"] != "p" {
		t.Fatalf("recurring, default project: %v", f)
	}
	p = addPlan{Title: "c", When: When{Date: time.Date(2026, 12, 7, 0, 0, 0, 0, time.Local), Min: -1}}
	if f = p.fields(""); f["due_date"] != "2026-12-07" || f["due_datetime"] != nil {
		t.Fatalf("all-day: %v", f)
	}
	if f = (addPlan{Title: "c", When: When{Min: -1}}).fields(""); len(f) != 1 {
		t.Fatalf("no date: %v", f)
	}
}

func TestAddWithAI(t *testing.T) {
	f, m := fixture(t)
	var asked atomic.Int32
	var sent atomic.Value
	m.ai = func(text string, _ time.Time) (*aiResult, error) {
		asked.Add(1)
		sent.Store(text)
		return &aiResult{Content: "歯医者", Date: sp("2026-12-07"), Time: sp("15:00")}, nil
	}
	m = press(t, m, "a")
	m = typeText(t, m, "明日15時 歯医者 #work p2 @health")
	// enter before the debounce fires: waits for the AI, then adds
	m = press(t, m, "enter")
	var got map[string]any
	for _, c := range f.calls {
		if strings.HasPrefix(c, "addtask ") {
			json.Unmarshal([]byte(strings.TrimPrefix(c, "addtask ")), &got)
		}
	}
	if got["content"] != "歯医者" || got["project_id"] != "work" || got["priority"] != float64(3) ||
		!reflect.DeepEqual(got["labels"], []any{"health"}) || got["due_datetime"] == nil {
		t.Fatalf("AI add: %v (calls %v)", got, f.calls)
	}
	if sent.Load() != "明日15時 歯医者" {
		t.Fatalf("tokens must not reach the AI: %q", sent.Load())
	}
	if !strings.Contains(m.status, "歯医者") || !strings.Contains(m.status, "✨") {
		t.Fatalf("status: %q", m.status)
	}

	// preview shows the AI's reading once it's in
	n := asked.Load()
	m = press(t, m, "a")
	m = typeText(t, m, "明日15時 歯医者")
	mm, _ := m.Update(aiTickMsg{seq: m.aiSeq, text: "明日15時 歯医者"})
	m = mm.(model)
	if s := screen(m); !strings.Contains(s, "Mon, 07 Dec 2026  tomorrow") || !strings.Contains(s, "15:00") || !strings.Contains(s, "parsed by aichat") {
		t.Fatalf("preview:\n%s", s)
	}
	m = press(t, m, "enter")
	if asked.Load() != n {
		t.Fatal("cached answer is reused, not asked again")
	}
}

func TestAddAIForceAndFallback(t *testing.T) {
	f, m := fixture(t)
	m.ai = func(text string, _ time.Time) (*aiResult, error) { return nil, errors.New("offline") }
	m = press(t, m, "a")
	m = typeText(t, m, "rapat besok jam 10")
	m = press(t, m, "enter")
	if !f.called("add rapat besok jam 10 today") || !strings.Contains(m.status, "offline") {
		t.Fatalf("AI failure falls back to quick add: %v %q", f.calls, m.status)
	}

	m.ai = func(text string, _ time.Time) (*aiResult, error) {
		return &aiResult{Content: "gym", Every: sp("every monday at 19:00")}, nil
	}
	m = press(t, m, "5", "a")
	m = typeText(t, m, "gym mondays 7")
	mm, cmd := m.Update(tea_ctrl('a'))
	m = run(t, mm.(model), cmd)
	m = press(t, m, "enter")
	if !f.called(`addtask {"content":"gym","due_lang":"en","due_string":"every monday at 19:00"}`) {
		t.Fatalf("ctrl+a forces the AI on English: %v", f.calls)
	}
}

func TestAddPanel(t *testing.T) {
	_, m := fixture(t)
	m = press(t, m, "a")
	m = typeText(t, m, "call bob fri 3pm #wor p1 @phone // ask about lease")
	s := screen(m)
	for _, want := range []string{"call bob", "Fri, 11 Dec 2026  in 5 days", "15:00", "Work", "@phone", "p1", "ask about lease",
		"December 2026", "Fri 11 Dec  1 due", "Ship release"} {
		if !strings.Contains(s, want) {
			t.Errorf("panel lacks %q:\n%s", want, s)
		}
	}
	m.input.SetValue("water plants #zzz")
	s = screen(m)
	for _, want := range []string{"#zzz: no such project", "Sun, 06 Dec 2026  today (added in Today)", "Call Bob"} {
		if !strings.Contains(s, want) {
			t.Errorf("panel lacks %q:\n%s", want, s)
		}
	}
	m.input.SetValue("ask boss /Meetings tomorrow")
	if s = screen(m); !strings.Contains(s, "Todoist decides") {
		t.Errorf("section syntax goes to Todoist:\n%s", s)
	}
}

func tea_ctrl(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }

// TODOIST_AI_LIVE=1 go test -run AILive -v asks the real aichat.
func TestAILive(t *testing.T) {
	if os.Getenv("TODOIST_AI_LIVE") == "" {
		t.Skip("set TODOIST_AI_LIVE=1")
	}
	for _, in := range []string{"明日15時 歯医者", "rapat besok jam 10 pagi", "setiap senin jam 7 malam gym"} {
		r, err := aichatParse(in, time.Now())
		if err != nil {
			t.Fatal(in, err)
		}
		t.Logf("%s → %q date=%s time=%s every=%s", in, r.Content, str(r.Date), str(r.Time), str(r.Every))
	}
}
