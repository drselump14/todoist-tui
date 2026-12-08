package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// ---- client against a fake server ----

func TestClient(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /tasks":
			if r.URL.Query().Get("cursor") == "" {
				json.NewEncoder(w).Encode(map[string]any{"results": []Task{{ID: "1", Content: "a"}}, "next_cursor": "c2"})
			} else {
				json.NewEncoder(w).Encode(map[string]any{"results": []Task{{ID: "2", Content: "b"}}, "next_cursor": nil})
			}
		case "GET /projects":
			json.NewEncoder(w).Encode(map[string]any{"results": []Project{{ID: "p", Name: "Inbox", Inbox: true}, {ID: "old", Archived: true}}})
		case "POST /tasks/quick":
			var b map[string]string
			json.NewDecoder(r.Body).Decode(&b)
			json.NewEncoder(w).Encode(Task{ID: "9", Content: b["text"]})
		case "POST /tasks":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			json.NewEncoder(w).Encode(Task{ID: "10", Content: b["content"].(string)})
		case "POST /tasks/9":
			json.NewEncoder(w).Encode(Task{ID: "9"})
		case "POST /tasks/9/close", "POST /tasks/9/reopen", "POST /tasks/9/move":
			w.WriteHeader(204)
		case "DELETE /tasks/gone", "POST /tasks/gone/close":
			w.WriteHeader(404)
		default:
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	c := &Client{Token: "tok", API: srv.URL, HTTP: srv.Client()}
	ctx := context.Background()

	ts, err := c.Tasks(ctx)
	if err != nil || len(ts) != 2 || ts[1].ID != "2" {
		t.Fatalf("tasks over pages: %v %+v", err, ts)
	}
	ps, err := c.Projects(ctx)
	if err != nil || len(ps) != 1 || !ps[0].Inbox {
		t.Fatalf("projects (archived dropped): %v %+v", err, ps)
	}
	if nt, err := c.QuickAdd(ctx, "buy milk tomorrow"); err != nil || nt.ID != "9" {
		t.Fatalf("quick add: %v %+v", err, nt)
	}
	if nt, err := c.AddTask(ctx, map[string]any{"content": "歯医者"}); err != nil || nt.ID != "10" || nt.Content != "歯医者" {
		t.Fatalf("add task: %v %+v", err, nt)
	}
	if _, err := c.Update(ctx, "9", map[string]any{"priority": 4}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func(context.Context, string) error{c.Close, c.Reopen} {
		if err := f(ctx, "9"); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Move(ctx, "9", "p"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(ctx, "gone"); err != nil {
		t.Fatal("closing a gone task is fine:", err)
	}
	if err := c.Delete(ctx, "gone"); err != nil {
		t.Fatal("deleting a gone task is fine:", err)
	}
	if _, err := (&Client{Token: "bad", API: srv.URL, HTTP: srv.Client()}).Tasks(ctx); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal("bad token:", err)
	}
}

func TestDue(t *testing.T) {
	d := &Due{Date: "2026-12-06"}
	if d.Day().Format("2006-01-02") != "2026-12-06" || d.Clock() != "" {
		t.Fatal(d.Day(), d.Clock())
	}
	d = &Due{Date: "2026-12-06T15:30:00"}
	if d.Clock() != "15:30" {
		t.Fatal(d.Clock())
	}
	var none *Due
	if !none.Day().IsZero() || none.Clock() != "" {
		t.Fatal("nil due")
	}
}

func TestLoadLinks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "todoist.json")
	if len(LoadLinks(p)) != 0 {
		t.Fatal("missing file")
	}
	os.WriteFile(p, []byte(`{"acc\u0000<m@x>":{"task_id":"7","account":"acc","message_id":"<m@x>","subject":"Invoice"}}`), 0o600)
	l := LoadLinks(p)
	if l["7"].Subject != "Invoice" {
		t.Fatalf("%+v", l)
	}
}

// ---- UI against a fake API ----

type fakeAPI struct {
	mu       sync.Mutex
	tasks    []Task
	closed   []Task
	projects []Project
	calls    []string
}

func (f *fakeAPI) log(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }

func (f *fakeAPI) Tasks(context.Context) ([]Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Task(nil), f.tasks...), nil
}
func (f *fakeAPI) Projects(context.Context) ([]Project, error) { return f.projects, nil }
func (f *fakeAPI) QuickAdd(_ context.Context, text string) (Task, error) {
	f.log("add " + text)
	t := Task{ID: "new", Content: text, ProjectID: "inbox"}
	f.mu.Lock()
	f.tasks = append(f.tasks, t)
	f.mu.Unlock()
	return t, nil
}
func (f *fakeAPI) AddTask(_ context.Context, fields map[string]any) (Task, error) {
	b, _ := json.Marshal(fields)
	f.log("addtask " + string(b))
	t := Task{ID: "new", Content: fields["content"].(string), ProjectID: "inbox"}
	f.mu.Lock()
	f.tasks = append(f.tasks, t)
	f.mu.Unlock()
	return t, nil
}
func (f *fakeAPI) Update(_ context.Context, id string, fields map[string]any) (Task, error) {
	b, _ := json.Marshal(fields)
	f.log("update " + id + " " + string(b))
	return Task{ID: id}, nil
}
func (f *fakeAPI) Move(_ context.Context, id, p string) error {
	f.log("move " + id + " " + p)
	return nil
}
func (f *fakeAPI) Close(_ context.Context, id string) error {
	f.log("close " + id)
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.tasks[:0]
	for _, t := range f.tasks {
		if t.ID != id {
			out = append(out, t)
		} else {
			f.closed = append(f.closed, t)
		}
	}
	f.tasks = out
	return nil
}
func (f *fakeAPI) Reopen(_ context.Context, id string) error {
	f.log("reopen " + id)
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.closed {
		if t.ID == id {
			f.tasks = append(f.tasks, t)
		}
	}
	return nil
}
func (f *fakeAPI) Delete(_ context.Context, id string) error { f.log("delete " + id); return nil }

func (f *fakeAPI) called(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == s {
			return true
		}
	}
	return false
}

var now = time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)

func fixture(t *testing.T) (*fakeAPI, model) {
	f := &fakeAPI{
		projects: []Project{{ID: "inbox", Name: "Inbox", Inbox: true}, {ID: "work", Name: "Work", Order: 1}},
		tasks: []Task{
			{ID: "late", Content: "Pay invoice", ProjectID: "work", Due: &Due{Date: "2026-12-04"}, Priority: 4},
			{ID: "today", Content: "Call Bob", ProjectID: "inbox", Due: &Due{Date: "2026-12-06T15:00:00"}},
			{ID: "sub", Content: "Find number", ProjectID: "inbox", ParentID: "today", Due: &Due{Date: "2026-12-06"}},
			{ID: "fri", Content: "Ship release", ProjectID: "work", Due: &Due{Date: "2026-12-11"}},
			{ID: "mail", Content: "Reply to landlord", ProjectID: "inbox"},
		},
	}
	links := filepath.Join(t.TempDir(), "todoist.json")
	os.WriteFile(links, []byte(`{"a\u0000m":{"task_id":"mail","account":"gmail","message_id":"m","subject":"Lease renewal"}}`), 0o600)
	m := newModel(f, links)
	m.now = func() time.Time { return now }
	m.opener = func(string) error { return nil }
	m.ai = nil // never the real aichat
	m.w, m.h = 100, 30
	return f, run(t, m, m.load())
}

// exec runs a cmd, dropping ones that wait (cursor blink, refresh tick).
func runCmd(cmd tea.Cmd) tea.Msg {
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(50 * time.Millisecond):
		return nil
	}
}

// run feeds cmds' messages back into the model until none are left.
func run(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	for range 50 {
		if cmd == nil {
			return m
		}
		msg := runCmd(cmd)
		if msg == nil {
			return m
		}
		if b, ok := msg.(tea.BatchMsg); ok {
			var next []tea.Cmd
			for _, c := range b {
				if c == nil {
					continue
				}
				if msg := runCmd(c); msg != nil {
					mm, cc := m.Update(msg)
					m = mm.(model)
					next = append(next, cc)
				}
			}
			cmd = tea.Batch(next...)
			continue
		}
		if _, ok := msg.(tickMsg); ok {
			return m
		}
		var mm tea.Model
		mm, cmd = m.Update(msg)
		m = mm.(model)
	}
	return m
}

func press(t *testing.T, m model, keys ...string) model {
	t.Helper()
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		mm, cmd := m.Update(msg)
		m = run(t, mm.(model), cmd)
	}
	return m
}

func typeText(t *testing.T, m model, s string) model {
	for _, r := range s {
		mm, cmd := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = run(t, mm.(model), cmd)
	}
	return m
}

func screen(m model) string { return ansi.Strip(m.render()) }

func TestTodayView(t *testing.T) {
	_, m := fixture(t)
	s := screen(m)
	for _, want := range []string{"Overdue", "Pay invoice", "Today · Sun Dec 6", "Call Bob", "15:00", "Find number"} {
		if !strings.Contains(s, want) {
			t.Errorf("today view lacks %q:\n%s", want, s)
		}
	}
	for _, not := range []string{"Ship release", "Reply to landlord"} {
		if strings.Contains(s, not) {
			t.Errorf("today view shows %q", not)
		}
	}
	// overdue first, subtask right under its parent
	if !(strings.Index(s, "Pay invoice") < strings.Index(s, "Call Bob") && strings.Index(s, "Call Bob") < strings.Index(s, "Find number")) {
		t.Errorf("order:\n%s", s)
	}
	if m.curTask().ID != "late" {
		t.Fatal("cursor starts on the first task, not a header:", m.curTask().ID)
	}
}

func TestViewsAndMail(t *testing.T) {
	_, m := fixture(t)
	m = press(t, m, "tab")
	if s := screen(m); !strings.Contains(s, "Ship release") || !strings.Contains(s, "Fri") {
		t.Errorf("upcoming:\n%s", s)
	}
	m = press(t, m, "4")
	s := screen(m)
	if !strings.Contains(s, "Reply to landlord") || !strings.Contains(s, "✉") || strings.Contains(s, "Pay invoice") {
		t.Errorf("mail view:\n%s", s)
	}
	m = press(t, m, "enter")
	if s := screen(m); !strings.Contains(s, "Lease renewal") {
		t.Errorf("details show the mail subject:\n%s", s)
	}
	m = press(t, m, "c", "j", "enter")
	if s := screen(m); m.view != viewProject || !strings.Contains(s, "#Work") || !strings.Contains(s, "Ship release") || strings.Contains(s, "Call Bob") {
		t.Errorf("project view:\n%s", s)
	}
}

func TestCompleteUndo(t *testing.T) {
	f, m := fixture(t)
	m = press(t, m, "x")
	if !f.called("close late") || strings.Contains(screen(m), "○ Pay invoice") {
		t.Fatalf("complete: %v\n%s", f.calls, screen(m))
	}
	m = press(t, m, "u")
	if !f.called("reopen late") {
		t.Fatal("undo:", f.calls)
	}
	// completing a parent takes its subtasks along
	m = press(t, m, "g", "j")
	if m.curTask().ID != "today" {
		t.Fatal(m.curTask().ID)
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	mm, _ := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if s := screen(mm.(model)); strings.Contains(s, "Find number") {
		t.Errorf("subtask left behind:\n%s", s)
	}
}

func TestAddEditDuePriorityDelete(t *testing.T) {
	f, m := fixture(t)
	m = press(t, m, "a")
	m = typeText(t, m, "water plants")
	m = press(t, m, "enter")
	if !f.called(`addtask {"content":"water plants","due_date":"2026-12-06"}`) {
		t.Fatal("adding in Today makes it due today:", f.calls)
	}
	m = press(t, m, "a")
	m = typeText(t, m, "dentist fri 3pm")
	m = press(t, m, "enter")
	fri3 := time.Date(2026, 12, 11, 15, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	if !f.called(`addtask {"content":"dentist","due_datetime":"` + fri3 + `"}`) {
		t.Fatal("the date shown is the date saved:", f.calls)
	}
	m = press(t, m, "c", "j", "enter", "a")
	m = typeText(t, m, "write report")
	m = press(t, m, "enter")
	if !f.called(`addtask {"content":"write report","project_id":"work"}`) {
		t.Fatal("adding in a project puts it there:", f.calls)
	}

	m = press(t, m, "1", "g", "e")
	m = typeText(t, m, " now")
	m = press(t, m, "enter")
	if !f.called(`update late {"content":"Pay invoice now"}`) {
		t.Fatal("edit:", f.calls)
	}
	m = press(t, m, "d")
	m.input.SetValue("")
	m = press(t, m, "enter")
	if !f.called(`update late {"due_string":"no date"}`) {
		t.Fatal("clear due:", f.calls)
	}
	m = press(t, m, "5", "/")
	m = typeText(t, m, "invoice")
	m = press(t, m, "enter", "p")
	if !f.called(`update late {"priority":1}`) {
		t.Fatal("priority p1 → p4:", f.calls)
	}
	m = press(t, m, "D", "n")
	if f.called("delete late") {
		t.Fatal("n keeps the task")
	}
	m = press(t, m, "D", "y")
	if !f.called("delete late") {
		t.Fatal("y deletes:", f.calls)
	}
}

func TestFilter(t *testing.T) {
	_, m := fixture(t)
	m = press(t, m, "5", "/")
	m = typeText(t, m, "ship")
	s := screen(m)
	if !strings.Contains(s, "Ship release") || strings.Contains(s, "Call Bob") {
		t.Errorf("filter:\n%s", s)
	}
	m = press(t, m, "enter", "esc")
	if !strings.Contains(screen(m), "Call Bob") {
		t.Error("esc clears the filter")
	}
}

func TestNarrow(t *testing.T) {
	_, m := fixture(t)
	m.w = 30
	for _, l := range strings.Split(m.render(), "\n") {
		if w := ansi.StringWidth(l); w > 30 {
			t.Fatalf("line wider than the screen (%d): %q", w, ansi.Strip(l))
		}
	}
}
