// Preload in the standalone server so prerendered pages count too.
import { subscribe } from 'node:diagnostics_channel';
import { readdirSync } from 'node:fs';

const pages = new Set(readdirSync(new URL('../dist/client/', import.meta.url), { recursive: true })
  .filter(name => name === 'index.html' || name.endsWith('/index.html'))
  .map(name => '/' + name.slice(0, -'index.html'.length)));
const totals = new Map();

subscribe('http.server.response.finish', ({ request, response }) => {
  if (request.method !== 'GET' || response.statusCode !== 200 ||
      request.headers.dnt === '1' || !request.headers.accept?.includes('text/html')) return;
  const path = request.url.split('?', 1)[0].replace(/\/?$/, '/');
  if (pages.has(path)) totals.set(path, (totals.get(path) ?? 0) + 1);
});

setInterval(() => {
  if (!totals.size) return;
  console.log(JSON.stringify({ pageViews: Object.fromEntries(totals) }));
  totals.clear();
}, 60 * 60 * 1000).unref();
