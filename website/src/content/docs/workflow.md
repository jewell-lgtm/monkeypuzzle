---
title: "Workflow guide"
order: 1
section: "Guides"
label: "Workflow"
---
<!-- Generated from docs/workflow.md by scripts/sync-docs.mjs — edit the source, then run `pnpm sync-docs`. -->
Each piece has its own Git worktree. You can switch pieces with uncommitted
edits, stack one piece on another and clean up after a merge. You can do all of this
without a Git forge. See the [Git Forge Plugin](/docs/git-forge/)
for reviews on GitHub or GitLab.

## Core concepts

The formal object model and the distinction between atomic noun commands and
composed workflows lives in [Atoms and workflows](/docs/atoms/). In short: a branch
is a layer recorded by mp; a piece adds a worktree and lifecycle state; a stack
records base→head relationships.

### Pieces

A **piece** is one change. Each piece:

- Has its own branch
- Lives in its own git worktree at `<repo>/.monkeypuzzle/pieces/<piece-name>/`, gitignored inside the repo
- Can have a parent piece, which makes it part of a [stack](#stacking)

Git still owns refs and linked checkouts, and optional terminal integrations
still own their sessions. mp owns neither abstraction: it owns the piece,
lineage, and lifecycle spanning them. See [Integrations](/docs/integrations/#multiplexers).

### Why worktrees?

- Switch between in-flight work without stashing
- Run tests in one piece while editing in another
- Keep a long-running dev server in one worktree and a fresh checkout in another
- Hooks have a stable `MP_WORKTREE_PATH` to chdir into

Use `mp worktrees` to inspect them: it is a management picker on a terminal and
a read-only JSON list without a TTY. See [the worktree atom](/docs/atoms/#worktree).

### Why hooks?

Use a shell hook to install dependencies in a new worktree or run tests before
a local merge. Run [mp history](/docs/commands/#mp-history) to see past transitions,
including those without hooks.

## A common recipe

For a project that allows local merges, start on main with
[shell integration](/docs/integrations/#shell) enabled.

```sh
mp create --name fix-login   # choose Switch to fix-login
# Edit and commit in the new worktree.
mp update          # bring in changes from main if needed
mp merge --local   # squash the piece into main
mp done            # remove the merged piece's worktree
```

For projects that require review, use the team's merge process.
The [Git Forge Plugin guide](/docs/git-forge/) covers draft requests and hosted merges.

### Gates and their bypasses

| Gate (default)                              | Bypass                                                                                              |
| ------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| `mp done` refuses an unmerged piece         | `--force` / stdin `{"force":true}` / `mp config set done_require_merged false` (branch kept)         |
| `mp merge` refuses when the target is ahead | `--no-update-check` / stdin `{"no_update_check":true}` / `mp config set merge_require_updated false` |
| `mp merge` refuses a piece with children    | `--reparent-children` (re-homes them) / `--force` (leaves them orphaned)                            |
| `mp abandon` refuses a dirty worktree       | `--force` (discards uncommitted changes — data-loss protection, not policy)                          |
| `mp cleanup` removes merged pieces only     | `is-piece-done.sh` decides what "merged" means (e.g. squash-merges)                                 |

Piece basics always available to every hook: `MP_PIECE_NAME`, `MP_WORKTREE_PATH`, `MP_REPO_ROOT`. Pieces placed on a remote box get two more; see [Remote development](/docs/remote-development/#hooks).

## Handovers

Use the [handover template](https://github.com/jewell-lgtm/monkeypuzzle/blob/main/templates/workflow/HANDOVER.template.md) to
describe the work, its constraints, and how to verify it. For review prompts,
see [Review workflow templates](/docs/reviewing/#review-workflow-templates).

Keep the brief with the work. Every agent that starts in the piece can find
the same notes, even when you change editors or start a fresh session.
Install or refresh the [mp skill](/docs/commands/#mp-skill) with `mp skill create`
in the project, or use `mp skill create --user` to make it available across projects.

Choose one of these ways to create the piece.

- Run `mp create` and press Tab to select **Handover file**. Enter a path and press Enter.
- Choose **Markdown** to type or paste the brief. Enter adds a line. Ctrl+S creates the piece.
- Pass an existing file with `mp create --handover ~/handovers/preserve-basket.md`.
- Pipe Markdown into `mp create --handover -`.

```bash
printf '%s\n' '# Preserve basket' 'Add an item as a guest, then sign in.' \
  'The basket empties. Write a failing test.' | mp create --handover -
```

The file stem or first `# Heading` supplies the piece name. Use `--name` to
override it. Without either, mp generates a name. Start your agent in the
new worktree. The skill tells it to check `mp status --json` for the handover.

By default mp writes `.DONOTCOMMIT/HANDOVER.md` under the worktree root
before running the setup hook. The file is private to your checkout and
excluded from Git. Keep the original if you’ll need it after removing the
worktree. Change the destination for future pieces with
`mp config set handover_path .notes/brief.md`. Existing pieces remember
where their copies live.

Core handles the file. To launch an agent as well, use the optional
[Desk plugin](/docs/desk/) and `mp desk start --handover`.
One agent runs Desk, delegates tasks and routes questions and replies between
pieces. Each agent reports a short status and keeps its working context in its own piece.

## Stacking

Stack pieces when one change depends on another. Each piece records its
parent so mp can bring changes down the stack in order. See
[mp stack](/docs/commands/#mp-stack) for the flags.

```bash
mp create --name auth-model                  # base piece, off main
mp stack append --name auth-api              # branch above the tip, same worktree
mp stack prepend --name auth-schema          # piece between this piece and its parent
mp create --name auth-ui --parent auth-model # child piece, separate worktree
```

`append` is the lightweight, sequential form: another branch in the current
piece's worktree. `create --parent` is the parallel form: another piece with its
own worktree. Both record a base branch. See [Stack](/docs/atoms/#stack)
for the two ways to build a stack.

Keep the stack current as main moves and lower pieces change:

```bash
mp list                    # the local piece tree
mp stack sync              # preview: which pieces would be synced (dry-run)
mp stack sync --apply      # update main from origin, then merge each parent into its children
mp stack sync --strategy rebase --apply   # rebase instead of merge
mp stack continue          # after resolving a rebase conflict
mp stack undo              # restore every branch to the snapshot the last sync took
```

`mp sync` does the same for one piece: it merges `origin/<parent>` into the piece you're in.

When a lower piece merges, `mp done` (and `mp abandon`, `mp cleanup`) re-homes its children onto its parent. Preview with `mp stack sync`, then run `mp stack sync --apply` to restack them. To move a piece by hand, `mp stack set-parent --parent <piece|main>` (metadata only; sync restacks).

## Moving between pieces

```bash
mp create --name feature-a            # worktree A
mp create --name feature-b            # worktree B

mp                                    # picker over this repo's pieces and branches
mp go                                 # picker across every registered project
mp switch feature-a                   # by piece or branch name
mp switch feat/new-idea --create      # brand-new name: create the piece on that branch
mp open feature-a                     # open the worktree in your editor
```

Without a multiplexer, `mp switch` prints the worktree path and `mp create` offers to switch. Load [`mp shell-init`](/docs/integrations/#follow-mp-into-the-worktree-mp-shell-init) and your shell follows mp into the worktree; without it, `cd "$(mp switch feature-a)"` does the same. [`mp open`](/docs/integrations/#editor-and-terminal-mp-open) hands the worktree to your editor or a new terminal window. With a multiplexer configured, `mp switch` attaches the piece's session instead; see [Integrations](/docs/integrations/#multiplexers).

### Across projects

Registered projects are addressable from anywhere:

```bash
mp go                                 # picker across every registered project
mp list --all                         # every piece in every registered project
mp agent list --all                   # live agents across all projects
mp history --json --since 24h         # lifecycle events on this machine
```

The tmux and herdr plugins read `mp go --json` for their cross-project
pickers. See [`mp go`](/docs/commands/#mp-go).

## Hooks

Hooks are executable scripts in `.monkeypuzzle/hooks/`, named after the transition they run at. Blocking hooks can stop an operation by exiting with a non-zero status. The setup hook runs in the background, and failures in `after-*` hooks produce a warning. The full list and every environment variable are in the [hooks reference](/docs/commands/#hooks).

### Pre-merge gate

Run tests before a merge can land:

```bash
# .monkeypuzzle/hooks/before-piece-merge.sh
#!/bin/bash
cd "$MP_WORKTREE_PATH"
go test ./... || exit 1
go vet ./... || exit 1
```

### Per-piece dev setup

To install dependencies automatically in each new worktree, create
`.monkeypuzzle/hooks/on-piece-create.sh` in the main checkout. If you already
have a hook, add the setup commands to it.

For a Go project, use this script.

```sh
#!/bin/sh
set -eu
cd "$MP_WORKTREE_PATH"
go mod download
```

Replace `go mod download` with your project's setup command if needed. Make
the file executable from the root of the main checkout.

```sh
chmod +x .monkeypuzzle/hooks/on-piece-create.sh
```

The next time you run `mp create`, mp starts the hook in the background.
You can enter the worktree while dependencies are still downloading.
If setup fails, mp keeps the piece. Check the log in the main checkout
for errors. For a piece named `fix-login`, run

```sh
tail -n 50 .monkeypuzzle/logs/on-piece-create-fix-login.log
```

Setting up a remote box for placed pieces has its own hook, `on-box-connect.sh`; see [Remote development](/docs/remote-development/#hooks).

### Post-merge promote

Cherry-pick onto a staging branch after merge. `mp merge` only knows about one downstream, so multi-stage deploys live in this hook:

```bash
# .monkeypuzzle/hooks/after-piece-merge.sh
#!/bin/bash
cd "$MP_REPO_ROOT"
git fetch origin staging:staging
git checkout staging
git merge "$MP_MAIN_BRANCH" --ff-only
git push origin staging
```

## Forge support

The [Git Forge Plugin](/docs/git-forge/) adds `mp pr`.

| Git forge | Review command |
| --- | --- |
| GitHub | `pr_provider: github`, uses `gh pr` for pull requests |
| GitLab | `pr_provider: gitlab`, uses `glab mr` for merge requests |

`mp pr create` pushes the branch and opens a PR/MR on the configured forge. Its title defaults to the piece name. Everything beyond that (labels, reviewers, downstream tickets) is hook territory.

### A worked example: GitLab MR with a label flip + reviewer

PHProcess-shape workflow: opening the MR flips it to "Doing", the user-driven ready-flip flips it to "Code Review ausstehend" and assigns a reviewer.

`.monkeypuzzle/hooks/after-pr-create.sh`:

```bash
#!/bin/bash
[ -z "$MP_PR_NUMBER" ] && exit 0
glab mr update "$MP_PR_NUMBER" --label Doing
```

`.monkeypuzzle/hooks/after-pr-ready.sh`:

```bash
#!/bin/bash
[ -z "$MP_PR_NUMBER" ] && exit 0
glab mr update "$MP_PR_NUMBER" \
  --label "Code Review ausstehend" --unlabel Doing \
  --reviewer my-reviewer
```

Then:

```bash
mp create --name add-login   # spawn the piece
# ... work ...
mp pr create --draft         # opens draft MR, "Doing" label flip fires
# ... self-review ...
mp pr ready                  # ready label flip + reviewer assignment fires
```

No `--reviewer` flag, no `--label` arg, no PHProcess-specific code in mp.

### Squash-merge detection

GitHub squash-merges aren't visible to git's `branch --merged`. Tell mp the piece is merged by exiting 0 from `is-piece-done.sh`:

```bash
# .monkeypuzzle/hooks/is-piece-done.sh
#!/bin/bash
branch="$(cd "$MP_WORKTREE_PATH" && git branch --show-current)"
gh pr list --head "$branch" --state merged --json number | grep -q '"number"'
```

### Slack ping on ready

```bash
# .monkeypuzzle/hooks/after-pr-ready.sh
#!/bin/bash
curl -sS -X POST -H 'Content-Type: application/json' \
  -d "{\"text\":\"PR ready: $MP_PR_URL\"}" "$SLACK_WEBHOOK_URL"
```

## Troubleshooting

### "Main branch is ahead"

`mp merge` refuses a stale piece by default (`--no-update-check` bypasses). One option is to pull main into the piece first:

```bash
mp update
# resolve any conflicts
mp merge
```

### Finding pieces on disk

```bash
mp list                                  # current repo
mp list --all                            # across all registered projects
ls .monkeypuzzle/pieces/                 # raw filesystem (from the repo root)
```

### Cleaning up

```bash
mp cleanup                               # preview merged pieces (dry-run by default)
mp cleanup --apply                       # remove all merged pieces
mp cleanup --dry-run                     # explicit preview (never prompts)

mp abandon foo                           # discard unmerged piece
mp abandon foo --force                   # also discard uncommitted changes
mp abandon foo --delete-branch           # also delete the git branch
```
