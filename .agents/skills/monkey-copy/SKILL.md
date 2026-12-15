---
name: monkey-copy
description: Write, edit or review Monkeypuzzle website copy, product UI, CLI messages, README introductions and release notes in the project's voice. Use for tone, headings, demos and unslop passes.
---

# Monkeypuzzle voice

Write like the developer who built the tool showing a colleague why they bothered.
They know Git. Give them a reason to care about a piece before teaching them the vocabulary.

On the homepage, explain what mp does before introducing an example. Give each
command a short example that makes sense on its own. Save named projects and
continuing stories for walkthroughs and tutorials. Put setup recipes and reference
material in the docs. Keep the homepage free of expandable FAQs and hidden instructions.
Keep a fix and its regression tests in the same piece. Show stacking with
a dependent change, such as a screen that uses a new API response. Show local merges. Keep Desk off the homepage.

Describe Desk as one agent owning the workflow across active pieces. Show agents
asking and answering through Desk. One status line per piece keeps the coordinating
agent’s context light. Each delegated agent owns its task and working context.
Lead with the exchange and use the board to show how Desk keeps track.
Call GitHub and GitLab Git forges. Use pull request for GitHub and merge
request for GitLab. The Git Forge Plugin (`forge`) adds `mp pr`. The
Machines Plugin (`machines`) manages remote pieces over SSH.

Write the marketing site and its walkthroughs in the present tense, as if the
intended workflow ships today. Omit roadmap labels and migration notes. Record
the differences from the installed CLI in `.DONOTCOMMIT/UX-FINDINGS.md` whenever
a demo or promise changes. Verify installation commands before publishing.
Show shortcuts as opt-in and explain the mnemonic with the setting that enables it.

For a walkthrough, start with something that happened at the keyboard. A review comes in halfway
through a change. A test fails on the second callback. Someone has six terminals
open and can hear a bell. Show what the person does next and what stays put.

Let the reader recognise the absurdity. A dry aside works when the observation
also explains the tool. Skip nerd credentials, pop culture quotes, memes, forced
banter and jokes at the user's expense. A page can be funny once. A command
someone runs fifty times a day should give the answer straight away.

In workflow prose, say “your agent”. In demos, label the agent “Coding Agent”
and the person giving instructions “You”. Keep these labels out of prose
and shell commands. Name real tools when documenting their actual integrations.

## Editing pass

- Read headings on their own. Keep a subheading only if it adds information.
  Cut decorative labels, repeated slogans and strings of punchy fragments.
- Prefer the actual noun and verb. Name the worktree, changed file, PR base or
  agent waiting for input. If another product could use the sentence unchanged,
  find the missing detail or delete it.
- Mention AI only when it matters who did the work. Say what the agent
  received, changed or asked. Give the person credit for the decision.
- Check commands and defaults against this checkout. Mark imagined interactions
  as previews. Keep technical terms precise, even when the surrounding prose is casual.
- In help, errors and setup steps, put the action or recovery first. Keep humour
  out of warnings. Preserve literal output, flags, paths and user-supplied quotes.
- Read the result aloud. Keep the bits a colleague would actually say. Cut the
  sales pitch and any sentence explaining why the previous line was clever.

## Examples

| Cut | Try |
| --- | --- |
| Effortlessly switch contexts. | Leave basket.ts half edited. Switch to the payment fix. It'll still be half edited when you get back. |
| AI-powered insights across your workflow. | The UI agent asks through Desk which field to check. The API agent replies with the field name. |
| One line here. The details in the piece. | What did the last session try? |
| Ship in small pieces. | Delete this heading. If the form signs people up for release notes, say so on the button. |

Use these to judge the tone. Write a fresh example for the actual task.
