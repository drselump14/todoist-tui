package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultAPI is Todoist's API (v1; REST v2 is gone).
const DefaultAPI = "https://api.todoist.com/api/v1"

// Client talks to the Todoist API.
type Client struct {
	Token string
	API   string
	HTTP  *http.Client
}

// NewClient is a client for the token found by Token.
func NewClient(tokenCmd string) (*Client, error) {
	tok, err := Token(tokenCmd)
	if err != nil {
		return nil, err
	}
	api := os.Getenv("TODOIST_API")
	if api == "" {
		api = DefaultAPI
	}
	return &Client{Token: tok, API: strings.TrimRight(api, "/"), HTTP: &http.Client{Timeout: 20 * time.Second}}, nil
}

// Token is the API token: from tokenCmd when given, else $TODOIST_TOKEN,
// else the keychain item mailsync uses (service mailsync, account
// todoist:token), else the todoist CLI's ~/.config/todoist/config.json.
func Token(tokenCmd string) (string, error) {
	if tokenCmd != "" {
		out, err := exec.Command("sh", "-c", tokenCmd).Output()
		if err != nil {
			return "", fmt.Errorf("token command: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if t := os.Getenv("TODOIST_TOKEN"); t != "" {
		return t, nil
	}
	if out, err := exec.Command("security", "find-generic-password", "-s", "mailsync", "-a", "todoist:token", "-w").Output(); err == nil {
		if t := strings.TrimSpace(string(out)); t != "" {
			return t, nil
		}
	}
	home, _ := os.UserHomeDir()
	if b, err := os.ReadFile(filepath.Join(home, ".config", "todoist", "config.json")); err == nil {
		var c struct {
			Token string `json:"token"`
		}
		if json.Unmarshal(b, &c) == nil && c.Token != "" {
			return c.Token, nil
		}
	}
	return "", errors.New("no Todoist token: set $TODOIST_TOKEN, -token-cmd, or ~/.config/todoist/config.json")
}

// Due is a task's due date.
type Due struct {
	Date      string `json:"date"` // YYYY-MM-DD or YYYY-MM-DDTHH:MM:SS[Z]
	String    string `json:"string"`
	Recurring bool   `json:"is_recurring"`
}

// Day is the due day (local), zero when unparsable.
func (d *Due) Day() time.Time {
	if d == nil || len(d.Date) < 10 {
		return time.Time{}
	}
	t, err := time.ParseInLocation("2006-01-02", d.Date[:10], time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Clock is the due time ("15:04") when the date has one.
func (d *Due) Clock() string {
	if d == nil || len(d.Date) < 16 {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, d.Date); err == nil {
		return t.Local().Format("15:04")
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", d.Date, time.Local); err == nil {
		return t.Format("15:04")
	}
	return ""
}

// Task is an active task.
type Task struct {
	ID          string   `json:"id"`
	ProjectID   string   `json:"project_id"`
	SectionID   string   `json:"section_id"`
	ParentID    string   `json:"parent_id"`
	Content     string   `json:"content"`
	Description string   `json:"description"`
	Labels      []string `json:"labels"`
	Priority    int      `json:"priority"` // 4 is p1 (urgent), 1 is p4
	Due         *Due     `json:"due"`
	ChildOrder  int      `json:"child_order"`
	AddedAt     string   `json:"added_at"`
	NoteCount   int      `json:"note_count"`
}

// Project is a project.
type Project struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
	Inbox    bool   `json:"inbox_project"`
	Order    int    `json:"child_order"`
	Archived bool   `json:"is_archived"`
	Deleted  bool   `json:"is_deleted"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &HTTPError{Code: resp.StatusCode, Body: strings.TrimSpace(string(b))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// HTTPError is a non-2xx reply.
type HTTPError struct {
	Code int
	Body string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("todoist: HTTP %d: %s", e.Code, e.Body) }

func isNotFound(err error) bool {
	var h *HTTPError
	return errors.As(err, &h) && h.Code == http.StatusNotFound
}

// pages follows next_cursor over a list endpoint.
func pages[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	var all []T
	cursor := ""
	for range 100 {
		p := path + "?limit=200"
		if cursor != "" {
			p += "&cursor=" + url.QueryEscape(cursor)
		}
		var page struct {
			Results    []T     `json:"results"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := c.do(ctx, http.MethodGet, p, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Results...)
		if page.NextCursor == nil || *page.NextCursor == "" {
			return all, nil
		}
		cursor = *page.NextCursor
	}
	return all, nil
}

// Tasks is every active task.
func (c *Client) Tasks(ctx context.Context) ([]Task, error) { return pages[Task](ctx, c, "/tasks") }

// Projects is every project not archived.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	ps, err := pages[Project](ctx, c, "/projects")
	if err != nil {
		return nil, err
	}
	out := ps[:0]
	for _, p := range ps {
		if !p.Archived && !p.Deleted {
			out = append(out, p)
		}
	}
	return out, nil
}

// QuickAdd adds a task from natural language ("pay rent tomorrow #Home p1").
func (c *Client) QuickAdd(ctx context.Context, text string) (Task, error) {
	var t Task
	err := c.do(ctx, http.MethodPost, "/tasks/quick", map[string]string{"text": text}, &t)
	return t, err
}

// AddTask adds a task from explicit fields (content, due_string,
// due_date, due_datetime, project_id, labels, priority, description).
func (c *Client) AddTask(ctx context.Context, fields map[string]any) (Task, error) {
	var t Task
	err := c.do(ctx, http.MethodPost, "/tasks", fields, &t)
	return t, err
}

// Update changes a task's fields (content, description, due_string,
// priority, labels).
func (c *Client) Update(ctx context.Context, id string, fields map[string]any) (Task, error) {
	var t Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id), fields, &t)
	return t, err
}

// Move puts a task in another project.
func (c *Client) Move(ctx context.Context, id, projectID string) error {
	return c.do(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/move", map[string]string{"project_id": projectID}, nil)
}

// Close completes a task (one already gone is fine).
func (c *Client) Close(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/close", nil, nil)
	if isNotFound(err) {
		return nil
	}
	return err
}

// Reopen undoes a completion.
func (c *Client) Reopen(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/reopen", nil, nil)
}

// Delete removes a task.
func (c *Client) Delete(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, "/tasks/"+url.PathEscape(id), nil, nil)
	if isNotFound(err) {
		return nil
	}
	return err
}

// MailLink is a task mailsync made from a mail (its todoist.json).
type MailLink struct {
	TaskID    string `json:"task_id"`
	Account   string `json:"account"`
	MessageID string `json:"message_id"`
	Subject   string `json:"subject"`
}

// DefaultLinks is where mailsync keeps its mail ↔ task links.
func DefaultLinks() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "mailsync", "todoist.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "mailsync", "todoist.json")
}

// LoadLinks is mailsync's links by task id (none when the file is absent).
func LoadLinks(path string) map[string]MailLink {
	out := map[string]MailLink{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var m map[string]MailLink
	if json.Unmarshal(b, &m) != nil {
		return out
	}
	for _, l := range m {
		if l.TaskID != "" {
			out[l.TaskID] = l
		}
	}
	return out
}
