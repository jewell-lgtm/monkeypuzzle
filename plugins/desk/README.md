# desk

A switchboard for delivering messages to and from agents running in separate
pieces. `mp desk` holds one line per piece mp knows, enough to tell you which
piece needs you and to take you there, and never a full view of any one piece.
The work, its context and its decisions stay in the piece, with its agent.

It ships with mp and is off until you switch it on:

```bash
mp plugin enable desk
```

It does four things:

- **start** work: create a piece and launch its agent from a prompt or a
  handover, without moving your focus;
- keep each agent's **status** line, which the agent writes about itself;
- show the **board**: every piece on the desk, the ones that need you first;
- **go**: take you to a piece's agent.

It also gives each agent two calls about its own piece: a **work log** it
appends to, and its **brief**, the prompt or handover it was started with. The
board shows neither.

It does not rank work, merge, review, or answer for an agent. Agents send
their news up as status lines. You can ask the desk to deliver a message to an
agent (`mp agent send`), and to bring back its reply (`mp agent read`). The
desk passes the message on in your words and hands the reply back as written,
without taking part in it. Its context keeps the board and nothing from inside
a piece. For a question about one piece, the desk usually puts you through
(`mp desk go`) and you ask the agent in its own pane.

## Commands

```bash
mp desk start --handover ~/notes/fix-login.md        # piece named fix-login
mp desk start --prompt "add dark mode" --project web
mp desk start --handover h.md -- --step grill        # args after -- go to the launcher
mp desk start --piece fix-login --handover h.md      # a piece that already exists

mp desk status set working "writing the migration"   # from the piece's worktree
mp desk status set waiting_on_human "GO for #1702: merge after CI"
mp desk status show
mp desk status clear                                 # take the piece off the desk

mp desk log add "migration written, tests next"      # append to the piece's work log
mp desk log show [-n 20]                             # read it, oldest first
mp desk brief                                        # the handover's path, or the prompt

mp desk board                 # this desk's pieces, the ones that need you first
mp desk board --all           # every piece mp knows, on any desk or none
mp desk go fix-login          # piece, project/piece, or piece id
```

Every command takes `--desk <id>`. Output is JSON when stdout is not a
terminal, or with `--json`.

`start` creates the piece. With `--piece` it takes one that already exists,
puts it on the desk and launches its agent; a piece already on this desk gets
the new brief and a new launch. A piece on another desk is refused.

### Statuses

An agent keeps its piece's line current whenever its next move changes. The
line is one sentence: what it waits on, or what it is doing.

| Status | Meaning | The line says |
| ------ | ------- | ------------- |
| `working` | the agent is on it | what it is doing |
| `waiting_on_human` | the next move is yours alone | the exact ask, and the words that unblock it |
| `blocked_on` | someone else's move | who, and what releases it |
| `held` | parked on purpose | what releases it |
| `done` | finished | the evidence (merged PR, ...) |

A piece that reports for the first time joins the current desk, so agents not
started by the desk show up too.

### Work log and brief

`mp desk log add` appends one timestamped line to the piece's work log: what
the agent did, decided or found. `mp desk log show` reads it back. A piece
that logs before it has a status joins the current desk, as with `status set`.

`mp desk brief` returns what `start` gave the piece: the handover's absolute
path, or the prompt when there was no handover. An agent runs it to get back
to its brief after a restart or a compacted context. A piece the desk did not
start has no brief, and the call fails.

### The board

Each row joins the stored line with what mp sees live: the piece's agent state
(`mp agent list --all`), its PR (`mp go`), and the box it lives on. Order:

1. needs you: an agent at a permission prompt (`blocked`), or `waiting_on_human`
2. `blocked_on` and `held`
3. working
4. no status
5. done

A line that contradicts mp is flagged rather than trusted: `working` with no
live agent, `done` or `waiting_on_human` while the agent is working, or no
line at all. Pieces mp no longer lists (done, abandoned, cleaned) drop off the
desk on the next board read. A project that fails to list keeps its rows.

### go

`mp desk go` runs `mp agent focus` in the piece's project, which lands on the
agent's pane, or on the piece's session when no agent is live. A piece placed
on a box gets an error naming the box.

## Desks and config

A desk is a named group of pieces: `pima`, `freelance`, `default`. The desk is
`--desk`, else `$MP_DESK`, else `default_desk` in the config, else `default`.

Config lives at `plugins/desk/config.json` under mp's config directory
(`~/.config/monkeypuzzle/` on Linux, `~/Library/Application Support/monkeypuzzle/`
on macOS, `MP_CONFIG_DIR` to move it):

```json
{
  "default_desk": "work",
  "desks": {
    "work": {
      "launcher": ["node", "~/bin/dispatch.mjs", "agent", "--worktree", "{worktree}", "--handover", "{handover}"]
    },
    "home": { "agent": ["codex"] }
  }
}
```

**launcher** is the command `start` runs once the piece exists. Each element is
one argument (no shell). `{worktree}` `{piece}` `{piece_id}` `{project}`
`{handover}` `{prompt}` `{desk}` are filled in, a leading `~/` is your home
directory, and the args after `--` are appended. It runs in the worktree, gets
the brief on stdin (the prompt, or "Read the handover at <path> and work it."),
and gets `MP_DESK`, `MP_DESK_PIECE`, `MP_DESK_PIECE_ID`, `MP_DESK_WORKTREE` and
`MP_DESK_HANDOVER` in its environment. Its output goes to stderr.

`start` waits for the launcher to exit, so a launcher hands the agent to a
session and returns rather than running it in the foreground. End it with
`mp agent start -- <agent command>`: that runs the agent in the piece's own
tmux or herdr session, where the board sees it and `mp desk go` reaches it.
The launcher can be written in anything; a shell script is enough:

```sh
#!/bin/sh
exec mp agent start -- claude --model opus "$(cat)"
```

**log** sends the work log somewhere other than the desk's database, for a
team that keeps it in the handover or a ticket:

```json
"work": { "log": { "add": ["~/bin/worklog.sh", "add", "{handover}"],
                   "show": ["~/bin/worklog.sh", "show", "{handover}"] } }
```

Both are written like the launcher and run in the piece's worktree with the
same placeholders and variables. `add` gets each `mp desk log add` line on
stdin and its time (RFC 3339) in `MP_DESK_LOG_AT`, and the line is not stored
in the database. `show` prints the log for `mp desk log show`.

Without a launcher, `start` runs `mp agent start -- <agent> "<brief>"`: the
desk's **agent** command (default `claude`) in the piece's session, created
detached. That needs tmux or herdr with the desk running inside it.

## State

The desk's database is `plugins/desk/desk.sqlite3` under mp's data directory
(`MP_DATA_DIR` moves it). It holds one row per piece on any desk, keyed by the
piece's id: desk, project, piece name, status, line, when it changed, and the
handover or prompt it started from, plus each piece's work log. Taking a piece
off the desk (`status clear`, or the piece leaving `mp list`) deletes its log.

The database is per machine. An agent on a box placed with `mp create --remote`
writes to that box's database, so the laptop's board shows the box's pieces
(from mp) without their lines.

## Skill

[skills/desk/SKILL.md](skills/desk/SKILL.md) turns a Claude or Codex session
into the desk. Install it where your agent finds skills, e.g.
`ln -s ~/monkeypuzzle/plugins/desk/skills/desk ~/.claude/skills/mp-desk`.
