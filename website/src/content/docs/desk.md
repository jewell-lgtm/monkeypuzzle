---
title: "Desk"
order: 5
section: "Plugins"
label: "Desk"
---
<!-- Generated from docs/desk.md by scripts/sync-docs.mjs — edit the source, then run `pnpm sync-docs`. -->
One agent runs Desk. It delegates tasks, tracks active pieces and passes messages between their agents. Each agent keeps its own brief, code and debugging history. Desk follows the workflow with one status line per piece.

## Set up Desk

Install the [Homebrew package or release archive](/docs/getting-started/#installation).
Keep `mp-desk` beside `mp` or on your PATH. If you installed only the CLI
with `go install`, use `make install` from a source checkout to get both binaries.

In an initialised repository, enable Desk and install both skills for the project.

```sh
mp plugin enable desk
mp desk skill install
```

Use `mp desk skill install --user` to make the skills available across projects instead. The installer writes `mp-desk` and `unstick` under `.agents/skills/` and links them from `.claude/skills/`. Running it again refreshes both files.

Open a fresh agent session and load the `mp-desk` skill. Use this session to coordinate the work. Run it inside [tmux or herdr](/docs/integrations/) to launch agents in separate sessions. Set the agent command or a custom launcher in [Desk's config](https://github.com/jewell-lgtm/monkeypuzzle/blob/main/plugins/desk/README.md#desks-and-config).

## Delegate a piece

Give the Desk agent a prompt or a handover. These commands start two pieces while you stay in your current session.

```sh
mp desk start --project api --name payment-timeout --prompt "Report pending payments on retries"
mp desk start --project web --handover ~/handovers/payment-ui.md
mp desk board
```

In a terminal, `mp desk board` groups pieces by topic. Use the arrow keys to inspect a status, Enter to focus a local piece, **r** to refresh and **q** to quit. Use `--plain` for an urgency-ordered snapshot or `--json` for scripts.

If you already have a piece, use `mp desk start --piece payment-ui --handover ~/handovers/payment-ui.md` in its project. To prepare a worktree without starting an agent, use [mp create with a handover](/docs/workflow/).

## Send a report without interrupting typing

Agents send reports to the local Desk inbox. Run these commands on the
same machine and desk. Choose a desk with `--desk` if needed.

```sh
mp desk inbox send "Payment retry checks passed"
mp desk inbox send < report.txt
mp desk inbox poll --wait 30s
mp desk inbox ack <id>
```

The sender gets a queue ID. The Desk agent polls on each turn and between
steps. A poll returns up to 20 pending messages, oldest first. Without
`--wait` it returns immediately. After recording a report, Desk acknowledges
its ID and the plugin deletes the entire row. Unacknowledged reports survive a restart. No command in this flow
types into a pane. Use the inbox for messages addressed to Desk and keep
the status line current for the board.

## Leave a closure

A closure is the status and one line an agent leaves when it hands control back. It tells Desk who can move the work forward. The agent updates it from the piece's worktree whenever that changes.

| Status | Example closure |
| --- | --- |
| `working` | Replaying a payment callback twice. |
| `blocked_on` | For payment-timeout: Which field should payment-ui check before enabling Pay? |
| `waiting_on_human` | Keep guest items when someone signs in, or replace them with the saved basket? |
| `held` | Resume after the staging freeze ends. |
| `done` | Duplicate callback test passed. One charge recorded. |

For example, the agent working on sign-in ends its turn with the question you need to answer.

```sh
mp desk status set waiting_on_human "Keep guest items or replace them with the saved basket?"
```

Once you answer, that same agent updates its line.

```sh
mp desk status set working "Merging guest items into the saved basket"
```

## Work through requests with /unstick

Type `/unstick` in the coordinating agent session. It reads `mp desk board --json` and walks through the pieces that need you, one at a time.

1. Read the project, piece and exact question. Reply, skip it for this pass, open the piece or stop.
2. Desk checks the question is still current before passing on your answer. For a permission prompt, handle it directly in the agent's pane.
3. Desk checks for an updated closure before moving on. It distinguishes agents that resumed from replies still awaiting confirmation.

A piece waiting on another agent can stay out of your queue. If a status looks stale, use `mp desk go web/payment-ui` to inspect the session. A skipped request stays on the board.

## Pass a question between agents

The UI agent can ask the API agent a question by naming the recipient in its closure.

```sh
mp desk status set blocked_on "For payment-timeout: Which field should payment-ui check before enabling Pay?"
```

When the Desk agent checks the board, it routes the question to the API agent and passes the answer back to the UI agent. Desk uses `mp agent send` and `mp agent read` in the corresponding projects on supported multiplexers. A closure records the request. The coordinating session handles delivery.

## Group pieces by outcome

A desk can span multiple projects. A topic groups the pieces needed for one outcome, even across repositories.

```sh
mp desk topic create checkout --brief "Prevent duplicate payments"
mp desk topic add checkout api/payment-timeout
mp desk topic add checkout web/payment-ui
mp desk topic show checkout
```

Use `mp desk --desk work board` for a named desk or `mp desk board --all` to see every piece. For model-assisted questions, configure [topics](https://github.com/jewell-lgtm/monkeypuzzle/blob/main/plugins/desk/README.md#topics) first. The model endpoint receives the topic brief, status, log excerpts and available review details. Check which data you can share before enabling it.

## Resume a piece

Inside the piece, `mp desk brief` retrieves the original prompt or handover path. Use `mp desk log add "Reproduced with two callbacks"` to record a finding and `mp desk log show` to read previous entries. Save any decisions you need to keep before clearing the piece. Removing it from the desk deletes its built-in log.
