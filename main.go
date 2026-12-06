// todoist-tui is a terminal UI for Todoist: Today, Upcoming, Inbox,
// projects, and the tasks mailsync made from mail.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
)

func main() {
	tokenCmd := flag.String("token-cmd", "", "shell command printing the API token")
	links := flag.String("links", DefaultLinks(), "mailsync's mail ↔ task links (todoist.json)")
	view := flag.String("view", "today", "start view: today, upcoming, inbox, mail, all")
	flag.Parse()

	c, err := NewClient(*tokenCmd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "todoist-tui:", err)
		os.Exit(1)
	}
	m := newModel(c, *links)
	for i, n := range []string{"today", "upcoming", "inbox", "mail", "all"} {
		if *view == n {
			m.view = i
		}
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "todoist-tui:", err)
		os.Exit(1)
	}
}
