# todoist-tui

A terminal UI for Todoist: Today, Upcoming, Inbox, projects, and the
tasks [mailsync](https://github.com/drselump14/mailsync) made from mail.

```
todoist-tui [-view today|upcoming|inbox|mail|all] [-token-cmd CMD] [-links PATH]
```

## Token

The first one found:

1. `-token-cmd` (a shell command printing it)
2. `$TODOIST_TOKEN`
3. the keychain item mailsync uses (service `mailsync`, account `todoist:token`)
4. the todoist CLI's `~/.config/todoist/config.json`

## Views

| View | Shows |
|---|---|
| Today | overdue, then today (by time, then priority) |
| Upcoming | the next 7 days, a header per day |
| Inbox | the Inbox project |
| Mail | tasks mailsync made from a mail (✉), with the mail's subject in the details |
| All | every task, by project |
| #Project | a project picked with `c` |

Subtasks sit under their parent. Rows show the priority (red p1, orange
p2, blue p3), the due date (red overdue, green today), `↻` recurring,
`@labels`, `#project`, `✉` from mail, `≡` has a description, `💬` comments.

## Keys

| Key | Does |
|---|---|
| `j`/`k`, `g`/`G`, `ctrl+d`/`ctrl+u` | move |
| `tab`/`shift+tab`, `1`–`5` | views |
| `c` | pick a project |
| `/` | filter (esc clears) |
| `x`, `space` | complete (`u` undoes) |
| `a` | add, in Todoist's quick-add language (`call bob fri 3pm #Work p1 @phone`). In Today without a date it is due today; in a project without `#Project` it goes there |
| `e` | edit the text |
| `d` | due date (`fri 3pm`, `every monday`; empty: no date) |
| `p` | cycle the priority |
| `D` | delete (asks) |
| `enter` | details: description, project, due, labels, the mail |
| `o` | open in the Todoist app |
| `l` | open the first link in the description (mailsync puts a Gmail link there) |
| `r` | refresh (also every 2 minutes) |
| `?` | help |
| `q` | quit |

Completing a ✉ task here is the same as in Todoist: mailsync's daemon
sees it within `todoist.poll` and unstars and archives the mail.

## Tests

`go test ./...`; `TODOIST_LIVE=1 go test -run Live -v` loads your account
read-only and prints counts.
