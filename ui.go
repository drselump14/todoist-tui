package main

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Views, cycled with tab. A project picked with c is shown as viewProject.
const (
	viewToday = iota
	viewUpcoming
	viewInbox
	viewMail
	viewAll
	viewProject
)

var viewNames = []string{"Today", "Upcoming", "Inbox", "Mail", "All"}

// Modes.
const (
	modeNormal = iota
	modeInput
	modeConfirm
	modePicker
	modeHelp
)

// Inputs.
const (
	inAdd    = "add"
	inEdit   = "edit"
	inDue    = "due"
	inFilter = "filter"
)

// API is what the UI needs from Todoist (a fake in tests).
type API interface {
	Tasks(ctx context.Context) ([]Task, error)
	Projects(ctx context.Context) ([]Project, error)
	QuickAdd(ctx context.Context, text string) (Task, error)
	AddTask(ctx context.Context, fields map[string]any) (Task, error)
	Update(ctx context.Context, id string, fields map[string]any) (Task, error)
	Move(ctx context.Context, id, projectID string) error
	Close(ctx context.Context, id string) error
	Reopen(ctx context.Context, id string) error
	Delete(ctx context.Context, id string) error
}

type model struct {
	api       API
	linksPath string
	now       func() time.Time
	opener    func(target string) error

	tasks    []Task
	projects map[string]Project
	projList []Project
	links    map[string]MailLink
	loaded   bool
	loading  bool

	view   int
	projID string
	filter string

	rows []row
	cur  int
	top  int

	w, h int

	mode      int
	input     textinput.Model
	inputKind string
	inputID   string
	confirm   string // prompt shown in modeConfirm
	confirmID string
	pickCur   int
	detail    bool

	undo   []Task
	status string
	err    string

	ai      AIFunc               // nil: no AI fallback
	aiSeq   int                  // debounce generation
	aiState string               // "", "waiting", "asking", or an error
	aiCache map[string]*aiResult // keyed by the text sent
	aiForce bool                 // ctrl+a: ask the AI even for English
	pending *pendingAdd          // enter pressed while the AI was still out
}

// pendingAdd is an add waiting for the AI's answer.
type pendingAdd struct {
	spec    addSpec
	text    string // what the AI was asked
	raw     string // the whole input, for the quick-add fallback
	view    int
	project string
}

type aiTickMsg struct {
	seq  int
	text string
}

type aiMsg struct {
	text string
	res  *aiResult
	err  error
}

// row is a visible line: a group header or a task (with its depth).
type row struct {
	header string
	task   *Task
	depth  int
}

type loadedMsg struct {
	tasks    []Task
	projects []Project
	err      error
}

type opMsg struct {
	what   string
	err    error
	reload bool
}

type tickMsg struct{}

const refreshEvery = 2 * time.Minute

func newModel(api API, linksPath string) model {
	ti := textinput.New()
	ti.Prompt = ""
	return model{
		api:       api,
		linksPath: linksPath,
		now:       time.Now,
		opener:    func(t string) error { return exec.Command("open", t).Run() },
		projects:  map[string]Project{},
		links:     map[string]MailLink{},
		input:     ti,
		ai:        aiFromEnv(),
		aiCache:   map[string]*aiResult{},
		w:         80,
		h:         24,
	}
}

func (m model) Init() tea.Cmd { return tea.Batch(m.load(), tick()) }

func tick() tea.Cmd { return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return tickMsg{} }) }

func (m model) load() tea.Cmd {
	api := m.api
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ps, err := api.Projects(ctx)
		if err != nil {
			return loadedMsg{err: err}
		}
		ts, err := api.Tasks(ctx)
		return loadedMsg{tasks: ts, projects: ps, err: err}
	}
}

// op runs a change in the background.
func op(what string, reload bool, f func(ctx context.Context) error) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return opMsg{what: what, err: f(ctx), reload: reload}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.input.SetWidth(max(10, m.w-20))
		m.clamp()
		return m, nil
	case tickMsg:
		if m.mode == modeNormal && !m.loading {
			m.loading = true
			return m, tea.Batch(m.load(), tick())
		}
		return m, tick()
	case loadedMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.err = ""
		m.loaded = true
		m.setData(msg.tasks, msg.projects)
		return m, nil
	case opMsg:
		if msg.err != nil {
			m.err = msg.what + ": " + msg.err.Error()
			m.status = ""
			m.loading = true
			return m, m.load()
		}
		m.err = ""
		m.status = msg.what
		if msg.reload {
			m.loading = true
			return m, m.load()
		}
		return m, nil
	case aiTickMsg:
		if msg.seq != m.aiSeq || m.mode != modeInput || m.inputKind != inAdd {
			return m, nil
		}
		m.aiState = "asking"
		return m, m.askAI(msg.text)
	case aiMsg:
		if msg.err != nil {
			if m.pending != nil && m.pending.text == msg.text {
				p := m.pending
				m.pending = nil
				m.status = ""
				return m, m.quickAdd(p.raw, p.view, p.project, " (AI: "+msg.err.Error()+"; sent as typed)")
			}
			m.aiState = msg.err.Error()
			return m, nil
		}
		m.aiCache[msg.text] = msg.res
		if m.aiState == "asking" {
			m.aiState = ""
		}
		if p := m.pending; p != nil && p.text == msg.text {
			m.pending = nil
			return m, m.addAI(p, msg.res)
		}
		return m, nil
	case opAddMsg:
		return m.Update(opMsg{what: msg.what, err: msg.err, reload: true})
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	if m.mode == modeInput {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

// setData takes a fresh load, keeping the cursor on the same task.
func (m *model) setData(ts []Task, ps []Project) {
	keep := ""
	if t := m.curTask(); t != nil {
		keep = t.ID
	}
	m.tasks = ts
	m.projects = map[string]Project{}
	m.projList = append([]Project(nil), ps...)
	sort.SliceStable(m.projList, func(i, j int) bool {
		a, b := m.projList[i], m.projList[j]
		if a.Inbox != b.Inbox {
			return a.Inbox
		}
		return a.Order < b.Order
	})
	for _, p := range ps {
		m.projects[p.ID] = p
	}
	m.links = LoadLinks(m.linksPath)
	if m.view == viewProject {
		if _, ok := m.projects[m.projID]; !ok {
			m.view, m.projID = viewToday, ""
		}
	}
	m.rebuild()
	if keep != "" {
		m.gotoTask(keep)
	}
}

func (m *model) inbox() string {
	for _, p := range m.projList {
		if p.Inbox {
			return p.ID
		}
	}
	return ""
}

func day(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

// in reports whether t belongs in the current view.
func (m *model) in(t Task) bool {
	if m.filter != "" {
		f := strings.ToLower(m.filter)
		hay := strings.ToLower(t.Content + " " + t.Description + " " + strings.Join(t.Labels, " ") + " " + m.projects[t.ProjectID].Name)
		if !strings.Contains(hay, f) {
			return false
		}
	}
	today := day(m.now())
	d := t.Due.Day()
	switch m.view {
	case viewToday:
		return !d.IsZero() && !d.After(today)
	case viewUpcoming:
		return !d.IsZero() && !d.Before(today) && d.Before(today.AddDate(0, 0, 8))
	case viewInbox:
		return t.ProjectID == m.inbox()
	case viewMail:
		_, ok := m.links[t.ID]
		return ok
	case viewProject:
		return t.ProjectID == m.projID
	}
	return true
}

func (m *model) projOrder(id string) int {
	for i, p := range m.projList {
		if p.ID == id {
			return i
		}
	}
	return len(m.projList)
}

// less orders tasks: by due day (none last), time, priority, project,
// then Todoist's own order.
func (m *model) less(a, b *Task) bool {
	if m.view != viewProject && m.view != viewInbox {
		da, db := a.Due.Day(), b.Due.Day()
		if !da.Equal(db) {
			if da.IsZero() || db.IsZero() {
				return db.IsZero()
			}
			return da.Before(db)
		}
		if ca, cb := a.Due.Clock(), b.Due.Clock(); ca != cb {
			if ca == "" || cb == "" {
				return ca != ""
			}
			return ca < cb
		}
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
	}
	if a.ProjectID != b.ProjectID {
		return m.projOrder(a.ProjectID) < m.projOrder(b.ProjectID)
	}
	return a.ChildOrder < b.ChildOrder
}

// group is the header a task falls under in the current view.
func (m *model) group(t *Task) string {
	today := day(m.now())
	switch m.view {
	case viewToday:
		if t.Due.Day().Before(today) {
			return "Overdue"
		}
		return "Today · " + today.Format("Mon Jan 2")
	case viewUpcoming:
		d := t.Due.Day()
		switch {
		case d.Equal(today):
			return "Today · " + d.Format("Mon Jan 2")
		case d.Equal(today.AddDate(0, 0, 1)):
			return "Tomorrow · " + d.Format("Mon Jan 2")
		}
		return d.Format("Monday · Jan 2")
	case viewAll, viewMail:
		if p, ok := m.projects[t.ProjectID]; ok {
			return p.Name
		}
		return "?"
	}
	return ""
}

// rebuild recomputes the visible rows: tasks in the view, sorted, grouped,
// subtasks under their parent when both are shown.
func (m *model) rebuild() {
	var shown []*Task
	ids := map[string]bool{}
	for i := range m.tasks {
		if m.in(m.tasks[i]) {
			shown = append(shown, &m.tasks[i])
			ids[m.tasks[i].ID] = true
		}
	}
	kids := map[string][]*Task{}
	var tops []*Task
	for _, t := range shown {
		if t.ParentID != "" && ids[t.ParentID] {
			kids[t.ParentID] = append(kids[t.ParentID], t)
		} else {
			tops = append(tops, t)
		}
	}
	sort.SliceStable(tops, func(i, j int) bool { return m.less(tops[i], tops[j]) })
	if m.view == viewAll || m.view == viewMail {
		sort.SliceStable(tops, func(i, j int) bool {
			return m.projOrder(tops[i].ProjectID) < m.projOrder(tops[j].ProjectID)
		})
	}
	m.rows = m.rows[:0]
	last := "\x00"
	var add func(t *Task, depth int)
	add = func(t *Task, depth int) {
		m.rows = append(m.rows, row{task: t, depth: depth})
		ks := kids[t.ID]
		sort.SliceStable(ks, func(i, j int) bool { return ks[i].ChildOrder < ks[j].ChildOrder })
		for _, k := range ks {
			add(k, depth+1)
		}
	}
	for _, t := range tops {
		if g := m.group(t); g != last && g != "" {
			m.rows = append(m.rows, row{header: g})
			last = g
		}
		add(t, 0)
	}
	m.clamp()
}

func (m *model) count() int {
	n := 0
	for _, r := range m.rows {
		if r.task != nil {
			n++
		}
	}
	return n
}

func (m *model) curTask() *Task {
	if m.cur >= 0 && m.cur < len(m.rows) {
		return m.rows[m.cur].task
	}
	return nil
}

// clamp keeps the cursor on a task row and in sight.
func (m *model) clamp() {
	if len(m.rows) == 0 {
		m.cur, m.top = 0, 0
		return
	}
	m.cur = min(max(m.cur, 0), len(m.rows)-1)
	if m.rows[m.cur].task == nil {
		m.step(1)
		if m.rows[m.cur].task == nil {
			m.step(-1)
		}
	}
	h := m.listHeight()
	if m.cur < m.top {
		m.top = m.cur
		if m.top > 0 && m.rows[m.top-1].task == nil {
			m.top-- // show the header above
		}
	}
	if m.cur >= m.top+h {
		m.top = m.cur - h + 1
	}
	m.top = max(0, min(m.top, len(m.rows)-h))
}

// step moves the cursor by one task row in dir, staying put at the ends.
func (m *model) step(dir int) {
	for i := m.cur + dir; i >= 0 && i < len(m.rows); i += dir {
		if m.rows[i].task != nil {
			m.cur = i
			return
		}
	}
}

func (m *model) move(n int) {
	dir := 1
	if n < 0 {
		dir, n = -1, -n
	}
	for range n {
		m.step(dir)
	}
	m.clamp()
}

func (m *model) gotoTask(id string) {
	for i, r := range m.rows {
		if r.task != nil && r.task.ID == id {
			m.cur = i
			m.clamp()
			return
		}
	}
	m.clamp()
}

func (m *model) setView(v int) {
	m.view = v
	m.cur, m.top = 0, 0
	m.detail = false
	m.rebuild()
}

func (m *model) startInput(kind, id, value, placeholder string) tea.Cmd {
	m.mode = modeInput
	m.inputKind, m.inputID = kind, id
	m.aiForce, m.aiState = false, ""
	m.input.Placeholder = placeholder
	m.input.SetValue(value)
	m.input.CursorEnd()
	m.input.SetWidth(max(10, m.w-20))
	return m.input.Focus()
}

func (m model) key(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	if s == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.mode {
	case modeHelp:
		m.mode = modeNormal
		return m, nil
	case modeInput:
		return m.inputKey(k)
	case modeConfirm:
		m.mode = modeNormal
		if s == "y" || s == "Y" {
			id := m.confirmID
			m.remove(id)
			api := m.api
			return m, op("deleted", true, func(ctx context.Context) error { return api.Delete(ctx, id) })
		}
		m.status = "kept"
		return m, nil
	case modePicker:
		return m.pickerKey(s)
	}
	m.status = ""
	t := m.curTask()
	switch s {
	case "q":
		return m, tea.Quit
	case "?":
		m.mode = modeHelp
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "ctrl+d", "pgdown":
		m.move(m.listHeight() / 2)
	case "ctrl+u", "pgup":
		m.move(-m.listHeight() / 2)
	case "g", "home":
		m.cur = 0
		m.clamp()
	case "G", "end":
		m.cur = len(m.rows) - 1
		m.step(-1)
		m.move(1)
	case "tab":
		v := m.view + 1
		if v == viewProject && m.projID == "" || v > viewProject {
			v = viewToday
		}
		m.setView(v)
	case "shift+tab":
		v := m.view - 1
		if v < 0 {
			v = viewAll
			if m.projID != "" {
				v = viewProject
			}
		}
		m.setView(v)
	case "1", "2", "3", "4", "5":
		m.setView(int(s[0] - '1'))
	case "c":
		m.mode = modePicker
		m.pickCur = 0
		for i, p := range m.projList {
			if p.ID == m.projID {
				m.pickCur = i
			}
		}
	case "/":
		return m, m.startInput(inFilter, "", m.filter, "filter tasks")
	case "esc":
		if m.detail {
			m.detail = false
		} else if m.filter != "" {
			m.filter = ""
			m.rebuild()
		}
	case "r":
		m.loading = true
		m.status = "refreshing…"
		return m, m.load()
	case "a":
		ph := "task text: tomorrow 9am #Project @label p1"
		return m, m.startInput(inAdd, "", "", ph)
	case "enter":
		if t != nil {
			m.detail = !m.detail
			m.clamp()
		}
	case "x", " ", "space":
		if t == nil {
			return m, nil
		}
		return m, m.complete(*t)
	case "u":
		if len(m.undo) == 0 {
			m.status = "nothing to undo"
			return m, nil
		}
		last := m.undo[len(m.undo)-1]
		m.undo = m.undo[:len(m.undo)-1]
		m.tasks = append(m.tasks, last)
		m.rebuild()
		m.gotoTask(last.ID)
		api, id := m.api, last.ID
		return m, op("reopened "+short(last.Content), true, func(ctx context.Context) error { return api.Reopen(ctx, id) })
	case "e":
		if t != nil {
			return m, m.startInput(inEdit, t.ID, t.Content, "")
		}
	case "d":
		if t != nil {
			v := ""
			if t.Due != nil {
				v = t.Due.String
			}
			return m, m.startInput(inDue, t.ID, v, "due: today, fri 3pm, every monday, jan 5 (empty: no date)")
		}
	case "p":
		if t == nil {
			return m, nil
		}
		// p4 → p3 → p2 → p1 → p4 (API: 1 → 2 → 3 → 4 → 1)
		pr := t.Priority%4 + 1
		t.Priority = pr
		api, id := m.api, t.ID
		return m, op(fmt.Sprintf("priority p%d", 5-pr), false, func(ctx context.Context) error {
			_, err := api.Update(ctx, id, map[string]any{"priority": pr})
			return err
		})
	case "D":
		if t != nil {
			m.mode = modeConfirm
			m.confirm = "Delete “" + short(t.Content) + "”? y/n"
			m.confirmID = t.ID
		}
	case "o":
		if t != nil {
			err := m.opener("todoist://task?id=" + t.ID)
			if err != nil {
				err = m.opener("https://app.todoist.com/app/task/" + t.ID)
			}
			if err != nil {
				m.err = "open: " + err.Error()
			}
		}
	case "l":
		if t == nil {
			return m, nil
		}
		u := urlRe.FindString(t.Description)
		if u == "" {
			m.status = "no link in this task"
			return m, nil
		}
		if err := m.opener(u); err != nil {
			m.err = "open: " + err.Error()
		}
	}
	return m, nil
}

var urlRe = regexp.MustCompile(`https?://[^\s)>\]]+`)

// complete closes a task now and on the server; u reopens it.
func (m *model) complete(t Task) tea.Cmd {
	m.remove(t.ID)
	m.undo = append(m.undo, t)
	if len(m.undo) > 20 {
		m.undo = m.undo[1:]
	}
	api, id := m.api, t.ID
	what := "done: " + short(t.Content) + " (u: undo)"
	if t.Due != nil && t.Due.Recurring {
		// a recurring task moves to its next date instead of going away
		return op(what, true, func(ctx context.Context) error { return api.Close(ctx, id) })
	}
	return op(what, false, func(ctx context.Context) error { return api.Close(ctx, id) })
}

// remove drops a task (and its subtasks) from the local list.
func (m *model) remove(id string) {
	gone := map[string]bool{id: true}
	for changed := true; changed; {
		changed = false
		for _, t := range m.tasks {
			if !gone[t.ID] && gone[t.ParentID] {
				gone[t.ID], changed = true, true
			}
		}
	}
	out := m.tasks[:0]
	for _, t := range m.tasks {
		if !gone[t.ID] {
			out = append(out, t)
		}
	}
	m.tasks = out
	cur := m.cur
	m.rebuild()
	m.cur = cur
	m.clamp()
}

func short(s string) string { return ansi.Truncate(s, 40, "…") }

func (m model) inputKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.mode = modeNormal
		m.input.Blur()
		return m, nil
	case "enter":
		m.mode = modeNormal
		m.input.Blur()
		return m, m.submit(strings.TrimSpace(m.input.Value()))
	case "ctrl+a":
		if m.inputKind == inAdd {
			if m.ai == nil {
				m.aiState = "AI off (needs aichat; TODOIST_TUI_AI=off disables)"
				return m, nil
			}
			m.aiForce = true
			return m, m.scheduleAI(0)
		}
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	if m.inputKind == inAdd {
		return m, tea.Batch(cmd, m.scheduleAI(aiDebounce))
	}
	if m.inputKind == inFilter {
		m.filter = m.input.Value()
		m.cur, m.top = 0, 0
		m.rebuild()
	}
	return m, cmd
}

var hasDate = regexp.MustCompile(`(?i)\b(today|tod|tomorrow|tmr|tonight|mon|tue|wed|thu|fri|sat|sun|next|every|in \d+|jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec|\d{1,2}(am|pm|:\d\d))`)

func (m *model) submit(v string) tea.Cmd {
	api := m.api
	switch m.inputKind {
	case inFilter:
		m.filter = v
		m.rebuild()
		return nil
	case inAdd:
		if v == "" {
			return nil
		}
		project := ""
		if m.view == viewProject {
			project = m.projID
		}
		p := m.plan(v)
		if p.Source == srcAsking {
			m.pending = &pendingAdd{spec: p.Spec, text: p.Spec.Rest, raw: v, view: m.view, project: project}
			m.status = "asking AI…"
			if m.aiState == "asking" {
				return nil // answer on its way
			}
			m.aiState = "asking"
			return m.askAI(p.Spec.Rest)
		}
		return m.savePlan(p, v, m.view, project, "")
	case inEdit:
		if v == "" {
			return nil
		}
		id := m.inputID
		for i := range m.tasks {
			if m.tasks[i].ID == id {
				m.tasks[i].Content = v
			}
		}
		return op("renamed", false, func(ctx context.Context) error {
			_, err := api.Update(ctx, id, map[string]any{"content": v})
			return err
		})
	case inDue:
		id := m.inputID
		due := v
		if due == "" {
			due = "no date"
		}
		return op("due: "+due, true, func(ctx context.Context) error {
			_, err := api.Update(ctx, id, map[string]any{"due_string": due})
			return err
		})
	}
	return nil
}

// quickAdd sends text to Todoist's quick add, which parses it.
func (m *model) quickAdd(v string, view int, project, note string) tea.Cmd {
	if strings.Contains(v, "#") {
		project = ""
	}
	if view == viewToday && !hasDate.MatchString(v) {
		v += " today"
	}
	api := m.api
	mm := *m
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		t, err := api.QuickAdd(ctx, v)
		if err == nil && project != "" && t.ProjectID != project {
			if err = api.Move(ctx, t.ID, project); err == nil {
				t.ProjectID = project
			}
		}
		if err != nil {
			return opAddMsg{what: "add " + short(v), err: err}
		}
		return opAddMsg{what: mm.addedWhat(t) + note}
	}
}

// addAI adds a task the AI parsed once its answer is in.
func (m *model) addAI(p *pendingAdd, r *aiResult) tea.Cmd {
	m.status = ""
	pl := addPlan{Spec: p.spec, Title: strings.TrimSpace(r.Content), When: aiWhen(r), Source: srcAI}
	if pl.When.None() && p.view == viewToday {
		pl.When.Date = day(m.now())
	}
	return m.savePlan(pl, p.raw, p.view, p.project, "")
}

// savePlan saves what the add panel showed.
func (m *model) savePlan(p addPlan, raw string, view int, project, note string) tea.Cmd {
	if p.Source == srcTodoist {
		return m.quickAdd(raw, view, project, note)
	}
	if p.Source == srcAI {
		note += " ✨"
	}
	f := p.fields(project)
	api := m.api
	mm := *m
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		t, err := api.AddTask(ctx, f)
		if err != nil {
			return opAddMsg{what: "add " + short(p.Title), err: err}
		}
		return opAddMsg{what: mm.addedWhat(t) + note}
	}
}

// scheduleAI asks the AI about the add text after a pause in typing.
func (m *model) scheduleAI(wait time.Duration) tea.Cmd {
	m.aiSeq++
	if m.ai == nil {
		return nil
	}
	rest := splitAdd(m.input.Value(), m.projList).Rest
	if rest == "" || !(m.aiForce || needsAI(rest)) {
		m.aiState = ""
		return nil
	}
	if _, ok := m.aiCache[rest]; ok {
		m.aiState = ""
		return nil
	}
	m.aiState = "waiting"
	seq := m.aiSeq
	if wait == 0 {
		return func() tea.Msg { return aiTickMsg{seq, rest} }
	}
	return tea.Tick(wait, func(time.Time) tea.Msg { return aiTickMsg{seq, rest} })
}

func (m *model) askAI(text string) tea.Cmd {
	ai, now := m.ai, m.now()
	return func() tea.Msg {
		r, err := ai(text, now)
		return aiMsg{text, r, err}
	}
}

type opAddMsg struct {
	what string
	err  error
}

func (m model) pickerKey(s string) (tea.Model, tea.Cmd) {
	switch s {
	case "esc", "q", "c":
		m.mode = modeNormal
	case "j", "down":
		m.pickCur = min(m.pickCur+1, len(m.projList)-1)
	case "k", "up":
		m.pickCur = max(m.pickCur-1, 0)
	case "enter":
		m.mode = modeNormal
		if m.pickCur < len(m.projList) {
			p := m.projList[m.pickCur]
			if p.Inbox {
				m.setView(viewInbox)
			} else {
				m.projID = p.ID
				m.setView(viewProject)
			}
		}
	}
	return m, nil
}

// ---- drawing ----

var (
	stTitle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("161"))
	stTab     = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	stTabOn   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Underline(true)
	stHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("252"))
	stDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("243"))
	stCur     = lipgloss.NewStyle().Background(lipgloss.Color("237"))
	stBar     = lipgloss.NewStyle().Foreground(lipgloss.Color("161")).Bold(true)
	stOver    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	stToday   = lipgloss.NewStyle().Foreground(lipgloss.Color("71"))
	stSoon    = lipgloss.NewStyle().Foreground(lipgloss.Color("141"))
	stLabel   = lipgloss.NewStyle().Foreground(lipgloss.Color("180"))
	stMail    = lipgloss.NewStyle().Foreground(lipgloss.Color("75"))
	stErr     = lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Bold(true)
	stOK      = lipgloss.NewStyle().Foreground(lipgloss.Color("71"))
	stFooter  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	stBox     = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	prioColor = map[int]string{4: "196", 3: "208", 2: "33", 1: "245"}
)

func (m *model) detailHeight() int {
	if !m.detail || m.curTask() == nil {
		return 0
	}
	return min(12, max(5, m.h/3))
}

func (m *model) listHeight() int { return max(1, m.h-4-m.detailHeight()) }

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m model) render() string {
	if m.mode == modeInput && m.inputKind == inAdd {
		return m.addPanel()
	}
	var b strings.Builder
	b.WriteString(m.tabs())
	b.WriteString("\n")
	h := m.listHeight()
	lines := 0
	switch {
	case !m.loaded && m.err == "":
		b.WriteString(stDim.Render("  loading…") + "\n")
		lines++
	case len(m.rows) == 0 && m.loaded:
		msg := "  nothing here"
		if m.view == viewToday && m.filter == "" {
			msg = "  nothing due today ✓"
		}
		b.WriteString(stDim.Render(msg) + "\n")
		lines++
	}
	if m.mode == modePicker {
		for _, l := range m.picker(h) {
			b.WriteString(l + "\n")
			lines++
		}
	} else {
		for i := m.top; i < len(m.rows) && i < m.top+h; i++ {
			b.WriteString(m.line(i) + "\n")
			lines++
		}
	}
	for ; lines < h; lines++ {
		b.WriteString("\n")
	}
	if dh := m.detailHeight(); dh > 0 && m.mode != modePicker {
		for _, l := range m.detailLines(dh) {
			b.WriteString(l + "\n")
		}
	}
	b.WriteString(m.statusLine() + "\n")
	b.WriteString(m.footer())
	if m.mode == modeHelp {
		return m.help()
	}
	return b.String()
}

func (m *model) viewName() string {
	if m.view == viewProject {
		return m.projects[m.projID].Name
	}
	return viewNames[m.view]
}

func (m *model) tabs() string {
	parts := []string{stTitle.Render(" todoist ")}
	for i, n := range viewNames {
		if i == m.view {
			parts = append(parts, stTabOn.Render(n))
		} else {
			parts = append(parts, stTab.Render(n))
		}
	}
	if m.projID != "" {
		n := "#" + m.projects[m.projID].Name
		if m.view == viewProject {
			parts = append(parts, stTabOn.Render(n))
		} else {
			parts = append(parts, stTab.Render(n))
		}
	}
	right := fmt.Sprintf("%d", m.count())
	if m.filter != "" {
		right = "/" + m.filter + " · " + right
	}
	if m.loading {
		right = "↻ " + right
	}
	left := strings.Join(parts, "  ")
	pad := m.w - lipgloss.Width(left) - lipgloss.Width(right) - 1
	return ansi.Truncate(left+strings.Repeat(" ", max(1, pad))+stDim.Render(right), m.w, "")
}

func (m *model) dueLabel(d *Due) (string, lipgloss.Style) {
	day0 := d.Day()
	if day0.IsZero() {
		return "", stDim
	}
	today := day(m.now())
	clock := d.Clock()
	var s string
	st := stDim
	switch diff := int(day0.Sub(today).Hours() / 24); {
	case diff < 0:
		st = stOver
		if diff == -1 {
			s = "yesterday"
		} else {
			s = day0.Format("Jan 2")
		}
	case diff == 0:
		st = stToday
		s = "today"
	case diff == 1:
		st = stSoon
		s = "tomorrow"
	case diff < 7:
		st = stSoon
		s = day0.Format("Mon")
	default:
		s = day0.Format("Jan 2")
		if day0.Year() != today.Year() {
			s = day0.Format("Jan 2 2006")
		}
	}
	if clock != "" {
		s += " " + clock
	}
	if d.Recurring {
		s += " ↻"
	}
	return s, st
}

func (m *model) line(i int) string {
	r := m.rows[i]
	if r.task == nil {
		return " " + stHeader.Render(ansi.Truncate(r.header, m.w-2, "…"))
	}
	t := r.task
	box := lipgloss.NewStyle().Foreground(lipgloss.Color(prioColor[max(1, t.Priority)]))
	mark := "○"
	if t.Priority > 1 {
		box = box.Bold(true)
	}
	var meta []string
	// in Today/Upcoming the header names the day: show only a time,
	// recurrence or (for overdue) the date
	if s, st := m.dueLabel(t.Due); s != "" {
		redundant := (m.view == viewToday || m.view == viewUpcoming) &&
			!t.Due.Day().Before(day(m.now())) && t.Due.Clock() == "" && !t.Due.Recurring
		if !redundant {
			meta = append(meta, st.Render(s))
		}
	}
	for _, l := range t.Labels {
		meta = append(meta, stLabel.Render("@"+l))
	}
	if m.view != viewProject && m.view != viewInbox && m.view != viewAll {
		if p, ok := m.projects[t.ProjectID]; ok && !p.Inbox {
			meta = append(meta, stDim.Render("#"+p.Name))
		}
	}
	if _, ok := m.links[t.ID]; ok {
		meta = append(meta, stMail.Render("✉"))
	}
	if strings.TrimSpace(t.Description) != "" {
		meta = append(meta, stDim.Render("≡"))
	}
	if t.NoteCount > 0 {
		meta = append(meta, stDim.Render(fmt.Sprintf("💬%d", t.NoteCount)))
	}
	right := strings.Join(meta, " ")
	indent := strings.Repeat("  ", r.depth)
	lead := " "
	if i == m.cur {
		lead = stBar.Render("▌")
	}
	head := lead + " " + indent + box.Render(mark) + " "
	room := m.w - lipgloss.Width(head) - lipgloss.Width(right) - 2
	content := t.Content
	if room < 10 {
		right = ""
		room = m.w - lipgloss.Width(head) - 1
	}
	content = ansi.Truncate(content, max(1, room), "…")
	gap := m.w - lipgloss.Width(head) - lipgloss.Width(content) - lipgloss.Width(right) - 1
	s := head + content + strings.Repeat(" ", max(1, gap)) + right
	if i == m.cur {
		return stCur.Render(ansi.Truncate(s, m.w, "") + strings.Repeat(" ", max(0, m.w-lipgloss.Width(s))))
	}
	return s
}

func (m *model) detailLines(h int) []string {
	t := m.curTask()
	w := m.w
	top := stBox.Render("┌" + strings.Repeat("─", max(0, w-2)) + "┐")
	var body []string
	body = append(body, stHeader.Render(t.Content))
	var info []string
	if p, ok := m.projects[t.ProjectID]; ok {
		info = append(info, "#"+p.Name)
	}
	if t.Due != nil {
		s, st := m.dueLabel(t.Due)
		info = append(info, st.Render(s)+stDim.Render(" ("+t.Due.String+")"))
	}
	info = append(info, fmt.Sprintf("p%d", 5-max(1, t.Priority)))
	for _, l := range t.Labels {
		info = append(info, stLabel.Render("@"+l))
	}
	body = append(body, stDim.Render(strings.Join(info, " · ")))
	if l, ok := m.links[t.ID]; ok {
		body = append(body, stMail.Render("✉ "+l.Subject)+stDim.Render(" · "+l.Account+" · done here archives the mail"))
	}
	if d := strings.TrimSpace(t.Description); d != "" {
		for _, l := range strings.Split(ansi.Wordwrap(d, w-4, " "), "\n") {
			body = append(body, l)
		}
	}
	out := []string{top}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		l = ansi.Truncate(l, w-4, "…")
		out = append(out, stBox.Render("│")+" "+l+strings.Repeat(" ", max(0, w-4-lipgloss.Width(l)))+" "+stBox.Render("│"))
	}
	return append(out, stBox.Render("└"+strings.Repeat("─", max(0, w-2))+"┘"))
}

func (m *model) picker(h int) []string {
	out := []string{" " + stHeader.Render("Projects") + stDim.Render("  enter: open · esc: back")}
	start := max(0, m.pickCur-h+3)
	for i := start; i < len(m.projList) && len(out) < h; i++ {
		p := m.projList[i]
		n := 0
		for _, t := range m.tasks {
			if t.ProjectID == p.ID {
				n++
			}
		}
		indent := ""
		if p.ParentID != "" {
			indent = "  "
		}
		s := fmt.Sprintf("   %s#%s %s", indent, p.Name, stDim.Render(fmt.Sprint(n)))
		if i == m.pickCur {
			s = stCur.Render(stBar.Render(" ▌") + " " + indent + "#" + p.Name + " " + stDim.Render(fmt.Sprint(n)))
		}
		out = append(out, s)
	}
	return out
}

func (m *model) statusLine() string {
	switch {
	case m.mode == modeInput:
		label := map[string]string{inAdd: "Add", inEdit: "Edit", inDue: "Due", inFilter: "Filter"}[m.inputKind]
		if m.inputKind == inAdd {
			label += " to " + m.viewName()
		}
		return stBar.Render(" "+label+" ▸ ") + m.input.View()
	case m.mode == modeConfirm:
		return stErr.Render(" " + m.confirm)
	case m.err != "":
		return stErr.Render(" " + ansi.Truncate(m.err, m.w-2, "…"))
	case m.status != "":
		return stOK.Render(" " + ansi.Truncate(m.status, m.w-2, "…"))
	}
	return ""
}

func (m *model) footer() string {
	s := " x:Done u:Undo a:Add e:Edit d:Due p:Priority D:Delete enter:Details o:Open l:Link tab:View c:Project /:Filter r:Refresh ?:Help q:Quit"
	switch m.mode {
	case modeInput:
		s = " enter:Save esc:Cancel"
		if m.inputKind == inAdd && m.ai != nil {
			s += " ctrl+a:AI"
		}
	case modePicker:
		s = " j/k:Move enter:Open esc:Back"
	}
	return stFooter.Render(ansi.Truncate(s, m.w, "…"))
}

const helpText = `todoist-tui

  j/k ↑/↓     move            g/G        top/bottom
  ctrl+d/u    half page       enter      details (description, mail)
  tab/S-tab   next/prev view  1-5        Today Upcoming Inbox Mail All
  c           pick a project  /          filter (esc clears)

  x / space   complete        u          undo the last completion
  a           add (natural language: "call bob fri 3pm #Work p1 @phone")
              in Today without a date it is due today;
              in a project without #Project it goes there;
              the footer previews it; other languages go via aichat
              (ctrl+a forces the AI)
  e           edit text       d          due date (empty: none)
  p           cycle priority  D          delete (asks)
  o           open in Todoist l          open the link in the description
  r           refresh (auto every 2 min)
  q           quit

  ✉ marks tasks mailsync made from a mail (Mail view lists them).
  Completing one here lets mailsync unstar and archive the mail.

  press any key`

func (m model) help() string {
	lines := strings.Split(helpText, "\n")
	for len(lines) < m.h {
		lines = append(lines, "")
	}
	return strings.Join(lines[:m.h], "\n")
}
