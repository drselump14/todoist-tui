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
| `a` | add, with a live preview (see [Adding](#adding)). In Today without a date it is due today; in a project without `#Project` it goes there |
| `ctrl+a` (while adding) | parse with the AI even for English |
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

## Adding

`a` opens an add panel, quickcal style: as you type, a card shows what
will be saved (title, 📅 date, 🕒 time, 🔁 recurrence, 📂 project,
🏷 labels, ⚑ priority, 📝 `// description`), a month marks the due day
(yellow: days with tasks), and a list shows what's already due that day.
Enter saves exactly what the card shows.

```
call bob fri 3pm #Work p1 @phone   → call bob · Fri 15:00 · Work
pay rent every 1st                  (→ Todoist; see below)
gym every monday 7pm                → gym · every monday at 19:00
dentist dec 24 at 10:30 // bring x-rays
standup 9am                         → tomorrow if 9am has passed
```

Dates are parsed here (today/tmr, weekdays, `next fri`, `dec 24`,
`24 dec`, `12/24` as month/day, `in 3 days`, `in 2 hours`, `the 15th`,
`next week`, `3pm`, `15:30`, `at 3` = 15:00, `morning`/`tonight`,
`every day/weekday/monday/2 weeks`, `daily`/`weekly`). A recurrence is
sent to Todoist as an English due string. Text with quick-add syntax
this doesn't parse (`/section`, `+assignee`, `!reminder`, `{deadline}`),
or date words it doesn't know, goes to Todoist's quick add as typed and
the card says so; the status line then shows what Todoist made of it.

Text in other languages (Japanese, accented words, Indonesian date words
like `besok`, `jam`) is parsed by [aichat](https://github.com/sigoden/aichat)
after a short pause in typing (`✨`); `ctrl+a` asks it for any text.
`#project`, `@labels`, `pN` and `// notes` are never sent to the AI.
When aichat fails, the text goes to quick add as typed.

```
明日15時 歯医者 #Home p2         → 歯医者 · tomorrow 15:00
rapat besok jam 10 pagi @work    → rapat · tomorrow 10:00
setiap senin jam 7 malam gym     → gym · every monday at 19:00
```

| Env | Effect |
|---|---|
| `TODOIST_TUI_AI=off` | no AI fallback |
| `TODOIST_TUI_AI_MODEL` | aichat model (default: aichat's default) |

Completing a ✉ task here is the same as in Todoist: mailsync's daemon
sees it within `todoist.poll` and unstars and archives the mail.

## Tests

`go test ./...`; `TODOIST_LIVE=1 go test -run Live -v` loads your account
read-only and prints counts.
