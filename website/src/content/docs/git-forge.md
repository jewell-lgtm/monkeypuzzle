---
title: "Git Forge Plugin"
order: 8
section: "Plugins"
label: "Git Forge"
---
<!-- Generated from docs/git-forge.md by scripts/sync-docs.mjs — edit the source, then run `pnpm sync-docs`. -->
GitHub and GitLab are Git forges. GitHub calls a proposed change a pull
request (PR). GitLab calls it a merge request (MR). The same `mp pr`
command works with both.

## Open a request

The Git Forge Plugin (`forge`) adds `mp pr`, review hooks and merges on the
forge. For stacked pieces, the parent branch is the default base for review.

Authenticate `gh` for GitHub or `glab` for GitLab. In a piece with committed
changes, run the following commands when you're ready to publish and request review.

```sh
mp pr create --draft   # push the branch and open a draft
mp pr ready            # mark it ready for review
```

For a child piece, the default base is its parent's branch. For example,
`search-ui` built on `search-api` shows just the UI changes in the diff.
Push the parent branch first so the base exists on the remote.

## Keep review and local work in sync

- Use [stack status](/docs/commands/#mp-stack-status) to inspect the current
  base branches. Review the differences before using `--apply-bases`, which edits
  requests on the forge.
- If your project requires review, follow its merge policy. The current
  [forge merge](/docs/commands/#mp-merge) uses the open PR or MR. It refuses
  a draft, the wrong base or unpushed changes.
- After a merge, [mp done](/docs/commands/#mp-done) checks the piece before
  removing the worktree. For merges made outside mp, see
  [squash-merge detection](/docs/workflow/#squash-merge-detection).

See [mp pr create](/docs/commands/#mp-pr-create), [mp pr ready](/docs/commands/#mp-pr-ready)
and the [hook reference](/docs/commands/#hooks) for the current flags and events.
