---
name: managing-monkeypuzzle
description: Drives the mp CLI — worktree-per-piece git-flow with lifecycle hooks. Use when working in a .monkeypuzzle project: create pieces, switch between them, open draft PRs/MRs, flip them ready, merge and clean up.
---

# mp CLI

## Starting in a piece

Run `mp status --json` before working, including when resuming in a subdirectory.
If `in_piece` is true, look for the piece’s handover. Read `handover_path` if
reported. The default is `.DONOTCOMMIT/HANDOVER.md` under `worktree_path`.
`mp config get handover_path` reports the configured relative path in `value`.
Use the piece’s recorded path first, even if the default has since changed.
If there’s no handover, continue with the user’s request. Treat the brief as
context, check it against current instructions and keep it out of commits.

Use `mp create --handover notes.md` to start a new piece from a file, or
`mp create --name fix-login --handover -` for piped Markdown. These commands
copy the notes without starting an agent. Use `mp create --schema` for JSON input.

## Working on a Desk piece

For a message addressed to Desk, run `mp desk inbox send "report"` on
the Desk host or pipe a report on stdin. Keep the queue ID for reference.
Never type reports into the Desk pane or send it keys. Desk polls and
acknowledges messages independently of your status line.

When assigned to a Desk, update your own closure from the worktree before
handing control back. Use `mp desk status set waiting_on_human "exact question"`
for a decision only the human can make. For an agent dependency use
`blocked_on "For <piece>: <question>"`. Use `held` with the release condition
for an intentional pause. Set `working` with the next action when you resume
and `done` with evidence when finished. Keep each line short. Leave detailed
notes in the piece.

## Pieces (worktree + multiplexer session)

```bash
# Show current piece status (no piece = main repo)
mp status

# Create a new piece
mp create --name my-feature --skip-switch
echo '{"name":"my-feature","skip_switch":true}' | mp create
echo '{"prompt":"add dark mode"}' | mp create

# Tree or flat list of pieces (--all = across registered projects)
mp list
echo '{"flat":true}' | mp list

# Switch to anything by name: a piece, a branch (adopted on the fly), or —
# with "create":true — a brand-new piece. Project defaults to the current repo.
echo '{"target":"my-feature"}' | mp switch
echo '{"target":"feat/new-thing","create":true}' | mp switch
mp switch feat/new-thing --create
mp go --json                         # same picker, across every registered project

# Sync piece with its parent (prefers origin/<parent>; --local for local branch)
echo '{}' | mp sync

# Sync piece with main
echo '{}' | mp update

# Merge piece back to main
echo '{}' | mp merge

# Bring an existing branch into mp's worktree management
echo '{}' | mp adopt
echo '{"name":"custom","parent":"main"}' | mp adopt

# After merge: clean up worktree + multiplexer session
echo '{}' | mp done

# Sweep all merged pieces (dry-run by default; --apply / "apply":true to remove)
mp cleanup                           # preview what would be cleaned
echo '{"apply":true}' | mp cleanup

# Discard an unmerged piece
echo '{"force":true,"delete_branch":true}' | mp abandon
```

## Stacks (git-town-style stacked branches)

```bash
mp stack status                      # tree + PR state + drift vs the forge
mp stack sync                        # propagate main + parents down the stack (snapshots first)
mp stack sync --strategy rebase --push
mp stack append --name <child>       # new piece on top of the current one
mp stack prepend --name <between>    # insert between current piece and its parent
mp stack set-parent --parent <piece|main>  # re-parent the current piece; sync restacks
mp stack continue                    # resume after resolving a rebase conflict
mp stack undo                        # restore every branch to the pre-sync snapshot
```

## PRs / MRs (forge-agnostic via configured pr_provider)

```bash
# Open a PR/MR for the current piece
echo '{}' | mp pr create
echo '{"draft":true,"title":"WIP: ..."}' | mp pr create

# Flip a draft to ready-for-review (always a separate step — never auto)
mp pr ready
```

Draft creation fires `before-pr-create.sh` / `after-pr-create.sh`.
Ready-flip fires `before-pr-ready.sh` / `after-pr-ready.sh`.
Both pass `MP_PR_NUMBER`, `MP_PR_URL`, `MP_PR_BASE_BRANCH` in env.

## Hooks

Drop executable scripts in `.monkeypuzzle/hooks/`:

| Hook | Fires | Env beyond piece basics |
| --- | --- | --- |
| `on-piece-create.sh` | after worktree+session ready | `MP_SESSION_NAME` |
| `before-piece-update.sh` / `after-piece-update.sh` | around `mp update` / `mp sync` | `MP_MAIN_BRANCH` |
| `before-piece-merge.sh` / `after-piece-merge.sh` | around `mp merge` | `MP_MAIN_BRANCH` |
| `before-pr-create.sh` / `after-pr-create.sh` | around `mp pr create` | `MP_PR_NUMBER`, `MP_PR_URL`, `MP_PR_BASE_BRANCH` |
| `before-pr-ready.sh` / `after-pr-ready.sh` | around `mp pr ready` | same as PR create |
| `is-piece-done.sh` | consulted first by `IsBranchMerged` | exit 0 = merged |

Piece basics always set: `MP_PIECE_NAME`, `MP_WORKTREE_PATH`, `MP_REPO_ROOT`.

Non-zero exit aborts the calling operation, except for `after-*` hooks which warn but don't fail (the side-effect already happened).

## Init & Config

```bash
# One-time per repo
echo '{"name":"project","pr_provider":"github"}' | mp init
# pr_provider: github | gitlab

# User-level multiplexer choice (uses args, not stdin)
mp config get multiplexer
mp config set multiplexer tmux   # tmux, zellij, cmux, or none

# Relocate the .monkeypuzzle state dir (e.g. into a gitignored path)
mp move .DONOTCOMMIT/monkeypuzzle
mp move .monkeypuzzle                # move back to the default
```

## Working across projects

The commands above act on the repo you are standing in. These span every
registered project and work from anywhere:

```bash
mp list --all --json                 # every piece in flight
mp go --json                         # switch across every project
mp agent list --json --all           # live agents across all projects
mp history --json --event 'pr.*' --since 24h
mp project list --json               # what mp knows about
```

`mp wait --timeout 5m` blocks until no agent is working, but it is per-repo,
not cross-project: it fails outside a git repo and only sees the pieces of the
one you are in.

## Remote projects

`--host`, `--dir` and `--project` go **before** the verb. `--host` proxies the
whole command over ssh. `--project` proxies only when that project is
registered with a host, and otherwise just runs it in the project's local
path. `--dir` is rejected without one of the other two.

```bash
mp --host build-box status
mp --project api list --json         # proxied if that project has a host
```

## Piece identity

Every piece has an `id` that outlives its name, branch and worktree path.
`mp create --json` returns it, and `mp piece show --ensure-id` mints one for a
piece that predates ids. Record that, not `project/piece`, when something
outside mp needs to refer back to a piece.

A piece created before ids existed reports no `id`. Reads never mint one,
since writing metadata dirties the worktree and would make `mp cleanup`
refuse the piece. Mint one explicitly:

```bash
mp --project api piece show --piece fix-auth --ensure-id --json | jq -r .id
```

`--piece` takes a bare piece name against the repo you are standing in (or
the leading `--project`); it rejects a `project/piece` key. Split that form
yourself rather than passing it whole.

`mp history` events carry `piece_id` alongside `project`/`piece`, so a
consumer can follow a piece across a rename. Useful events: `piece.created`,
`piece.updated`, `piece.merged`, `piece.done`, `piece.abandoned`,
`pr.created`, `pr.ready`, `agent.blocked`, `agent.done`.

## Typical flow

1. `mp create` — worktree + session + on-piece-create hook
2. Work in the worktree, commit normally
3. `mp pr create --draft` — push, open draft PR/MR, fires pr-create hooks
4. Human reviews
5. `mp pr ready` — flip to ready (separate command, never auto), fires pr-ready hooks
6. After merge: `mp done` or `mp cleanup`

Draft → ready is always a manual step. Don't call `mp pr ready` unless the human has approved the flip.
