// Route smoke test (regression guard for the nginx→node swap): every
// prerendered route must serve 200 with expected content from the node
// standalone server. Run after `pnpm build`: `pnpm smoke`.
import { spawn } from 'node:child_process';
import { mkdtempSync, readdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const PORT = process.env.SMOKE_PORT ?? '4399';
const ROUTES = [
  { path: '/', mustContain: 'Work on the pieces' },
  { path: '/privacy', mustContain: 'email me to unsubscribe' },
  { path: '/plugins', mustContain: 'mp plugin enable report' },
  { path: '/plugins/desk', mustContain: 'Which terminal just beeped?' },
  { path: '/docs/tmux/', mustContain: '@monkeypuzzle-key' },
  { path: '/docs/herdr/', mustContain: 'monkeypuzzle.open' },
  { path: '/docs/desk/', mustContain: '/unstick' },
  { path: '/docs/git-forge/', mustContain: 'Git Forge Plugin' },
  { path: '/workflow', mustContain: 'Terminal setup' },
  { path: '/docs/getting-started/', mustContain: 'mp' },
  { path: '/docs/commands/', mustContain: 'multiplexer' },
  { path: '/docs/integrations/', mustContain: 'mp open' },
];

for (const entry of readdirSync('dist/client/docs', { withFileTypes: true })) {
  const path = `/docs/${entry.name}/`;
  if (entry.isDirectory() && !ROUTES.some((route) => route.path === path)) {
    ROUTES.push({ path, mustContain: 'docs__article' });
  }
}

const server = spawn('node', ['--import', './scripts/page-counts.mjs', 'dist/server/entry.mjs'], {
  env: {
    ...process.env,
    TURNSTILE_SITE_KEY: '',
    TURNSTILE_SECRET_KEY: '',
    HOST: '127.0.0.1',
    PORT,
    // Point the sink at a throwaway dir so a smoke POST can never touch real data.
    WAITLIST_FILE: join(mkdtempSync(join(tmpdir(), 'smoke-')), 'waitlist.jsonl'),
  },
  stdio: ['ignore', 'pipe', 'pipe'],
});
server.stderr.on('data', (d) => process.stderr.write(d));

const fail = async (msg) => {
  console.error(`SMOKE FAIL: ${msg}`);
  server.kill();
  process.exit(1);
};

// Wait for the server to accept connections.
let up = false;
for (let i = 0; i < 50 && !up; i++) {
  try {
    await fetch(`http://127.0.0.1:${PORT}/`);
    up = true;
  } catch {
    await new Promise((r) => setTimeout(r, 200));
  }
}
if (!up) await fail('server did not start within 10s');

for (const path of ['/docs', '/docs/', '/docs/?from=nav']) {
  const res = await fetch(`http://127.0.0.1:${PORT}${path}`, { redirect: 'manual' });
  if (res.status !== 308 || res.headers.get('location') !== '/docs/getting-started/' + new URL(res.url).search)
    await fail(`${path} returned ${res.status} with location ${res.headers.get('location')}`);
}

for (const { path, mustContain } of ROUTES) {
  const res = await fetch(`http://127.0.0.1:${PORT}${path}`);
  if (res.status !== 200) await fail(`${path} returned ${res.status}`);
  const body = await res.text();
  if (!body.includes(mustContain)) await fail(`${path} missing expected content "${mustContain}"`);
  if (path === '/plugins' && (!body.includes('Git Forge Plugin') || !body.includes('Machines Plugin')))
    await fail('missing plugin descriptions');
  if (/\bplanned\b|will add the currently built-in|will take over the remote commands/i.test(body))
    await fail(path + ' contains roadmap copy');
  if (path === '/plugins' && (body.includes('<details') ||
      ['desk','tmux','herdr','git-forge','remote-development'].some(slug => !body.includes('href="/docs/' + slug + '/"')) ||
      body.includes('<kbd>m p</kbd>') || body.includes('Your workflow took years') ||
      body.split('class="picker-example"').length !== 3))
    await fail('check Desk guide link and static plugin pickers');
  if (path === '/plugins' && (!body.includes('Am I blocking anything right now?') ||
      !body.includes('! mp desk go csv-export') || body.includes('Desk / checkout')))
    await fail('expected a static Desk conversation on the plugins page');
  if (path === '/plugins/desk') {
    for (const message of ['payment-ui → Desk', 'Desk → payment-timeout', 'payment-timeout → Desk', 'Desk → payment-ui'])
      if (!body.includes(message)) await fail(path + ' missing Desk relay ' + message);
  }
  if (path === '/workflow') {
    for (const mode of ['none', 'tmux', 'herdr']) {
      if (body.split('data-environment="' + mode + '"').length !== 6 ||
          body.split('data-setup="' + mode + '"').length !== 6)
        await fail('workflow is missing copy or demos for ' + mode);
    }
    if (!body.includes('>Commit the fix</') || body.includes('<kbd>m p</kbd>') ||
        !body.includes('@monkeypuzzle-key') || !body.includes('monkeypuzzle.open'))
      await fail('check the commit heading and opt-in shortcut guides');
    if (body.includes('checkout-tests') || !body.includes('--parent payment-timeout --name payment-ui') ||
        !body.includes('git add payment.ts payment.test.ts')) await fail('keep regression tests with their fix');
    if (!body.includes('Work on two pieces in parallel') || !body.includes('mp create --handover') || !body.includes('HANDOVER.md'))
      await fail('missing handover walkthrough');
    if (/codex|claude/i.test(body) || !body.includes('✓ Coding Agent') ||
        /<(?:p|h[1-3])\b[^>]*>[^<]*Coding Agent/i.test(body)) {
      await fail('workflow must use Coding Agent only as the demo agent');
    }
  }
  if (path === '/') {
    const headings = [...body.matchAll(/<h3>([^<]+)<\/h3>/g)].map((match) => match[1]);
    if (!/<h2 id="meet">Meet mp.*?mp-logo__mark.*?<\/h2>\s*<div class="introduction">/s.test(body) ||
        headings[0] !== 'Create a piece') await fail('Meet mp introduction or first subsection changed');
    if (/fonts.googleapis.com|analytics.wire|<script[^>]+src="https:\/\/challenges.cloudflare.com/.test(body))
      await fail('external requests on initial page load');
    for (const mode of ['TUI', 'Flags', 'JSON']) {
      if (!body.includes(`<option>${mode}</option>`)) await fail('missing create mode ' + mode);
    }
    if (!headings.includes('Stacked pieces') ||
        headings.slice(-2).join('|') !== 'Works with your multiplexer|Same tool, different interfaces') {
      await fail('homepage feature list or order changed');
    }
    if (body.includes('mp desk board') || body.includes('mp pr create')) {
      await fail('plugin demo found on homepage');
    }
  }
  console.log(`ok ${path} (200, content matched)`);
}

const origin = 'http://127.0.0.1:' + PORT;
const config = await fetch(origin + '/api/signup');
if ((await config.json()).siteKey !== null) await fail('widget enabled without credentials');
const submission = await fetch(origin + '/_actions/subscribe', {
  method: 'POST', headers: { origin },
  body: new URLSearchParams({ email: 'test@example.org', 'cf-turnstile-response': 'fake' }),
});
if (!submission.ok || !(await submission.text()).includes('bot_check'))
  await fail('unguarded subscription action');
server.kill();
console.log('SMOKE PASS');
process.exit(0);
