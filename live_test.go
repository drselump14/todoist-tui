package main

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TODOIST_LIVE=1 go test -run Live: loads the real account read-only and
// prints counts only.
func TestLive(t *testing.T) {
	if os.Getenv("TODOIST_LIVE") == "" {
		t.Skip("TODOIST_LIVE not set")
	}
	c, err := NewClient("")
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(c, DefaultLinks())
	m.w, m.h = 120, 40
	msg := m.load()().(loadedMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	mm, _ := m.Update(msg)
	m = mm.(model)
	for v := range viewNames {
		m.setView(v)
		wide := 0
		for _, l := range strings.Split(m.render(), "\n") {
			if ansi.StringWidth(l) > m.w {
				wide++
			}
		}
		t.Logf("%-8s tasks=%d rows=%d too-wide=%d", viewNames[v], m.count(), len(m.rows), wide)
	}
	t.Logf("projects=%d links=%d", len(m.projList), len(m.links))
}
