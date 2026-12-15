# monkeypuzzle — website

The Monkeypuzzle marketing site. An [Astro](https://astro.build) static site that
implements the **Monkeypuzzle Design System** (claude.ai/design) — its tokens,
component primitives, and the `marketing` UI kit.

## Develop

Use Node 24 and pnpm 9.

```bash
pnpm install
pnpm dev        # http://localhost:4321
pnpm build      # static output → dist/
pnpm preview    # serve the built site
```

## Email capture (Astro Action)

The CTA band's form posts to the `subscribe` Astro Action (`src/actions/`),
which appends normalized emails to a JSONL file — `WAITLIST_FILE`, default
`./data/waitlist.jsonl`, mounted as a volume in production (k8s PVC at
`/data`). Core logic + tests live in `src/lib/waitlist.ts`. Because of the
action the site runs on the node adapter (`node dist/server/entry.mjs`);
pages are still fully prerendered. `security.allowedDomains` in
`astro.config.mjs` must list every host the site serves on, or Astro's CSRF
origin check rejects all form posts (Astro ≥5.18 behavior).

The form stores only the normalized address and signup time. It sends no mail.
Handle unsubscribe requests at m@mattjewell.co.uk. Pause writes before removing
the matching record from the mounted file, then resume service. Delete the list
when it closes. Keep the [privacy notice](src/pages/privacy.astro) current
when adding a mail provider or changing retention.

Configure a Managed Turnstile widget for `monkeypuzzle.dev` with pre-clearance
off. The signup endpoint defaults to the public `TURNSTILE_SITE_KEY` for this widget. Override it at runtime to rotate the key. Supply `TURNSTILE_SECRET_KEY` only through the deployment secret.
Keep local credentials outside the build context in the repository root’s
ignored `.DONOTCOMMIT/turnstile.env`. Missing or test keys pause signups.
On focus or submission the form requests the public key from `/api/signup`.
The server checks for a valid token for the site and the `subscribe` action
before writing. A filled honeypot returns success without writing.

The container preloads `scripts/page-counts.mjs` to log hourly totals for
known HTML pages to stdout. Restarting discards the unfinished hour.
To run the same counter locally after building, use
`node --import ./scripts/page-counts.mjs dist/server/entry.mjs`.

```bash
pnpm test    # vitest — waitlist + turnstile branches
pnpm smoke   # build first; serves dist/ and checks every route
```

(The old nav/CTA links to the mp-server login were removed on purpose — no
dead ends until the hosted dashboard launches.)

## Docs section (`/docs`)

The repo's `docs/*.md` are published at `/docs/<name>/`, rendered through an
Astro content collection (`src/content.config.ts`, pages in
`src/pages/docs/`). The markdown is **vendored** into `src/content/docs/` by
`pnpm sync-docs` (`scripts/sync-docs.mjs`) because the Docker build context
is `website/` alone and cannot see `../docs`. The sync lifts each doc's H1
into frontmatter and rewrites links — sibling docs become site routes,
anything outside `docs/` becomes a GitHub link — so nothing dead-ends. Edit
the source docs, run `pnpm sync-docs`, commit both; the
`src/lib/docs-sync.test.ts` freshness test fails on drift.

## Design system

Everything visual derives from the design system, vendored here so the site is
self-contained:

- `src/styles/tokens/*.css` — the `--mp-*` design tokens (colors, type, spacing,
  radii, shadows, motion, base). Fonts: Space Grotesk + JetBrains Mono.
- `src/styles/components.css` — component primitives (`.mp-btn`, `.mp-card`,
  `.mp-badge`, `.mp-term`, `.mp-logo`), ported from the DS React components.
- `src/styles/site.css` — marketing page layout (ported from the kit's `kit.css`).
- `src/components/*.astro` — `Logo`, `Button`, `Badge`, `Card`, `TerminalBlock`,
  `Icon` (Lucide), plus the page sections (`Nav`, `Hero`, `Features`, `Steps`,
  `CtaBand`, `Footer`).

To re-sync against the source design system, use the `/design-sync` skill.
