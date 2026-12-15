import { describe, expect, it, vi } from 'vitest';
import { verifyTurnstile, widgetKey } from './turnstile';

const env = { TURNSTILE_SITE_KEY: 'public-key', TURNSTILE_SECRET_KEY: 'private-key' };
const valid = { success: true, action: 'subscribe', hostname: 'monkeypuzzle.dev' };

describe('Turnstile signup gate', () => {
  it.each([
    {}, { ...env, TURNSTILE_SITE_KEY: '' }, { ...env, TURNSTILE_SECRET_KEY: ' ' },
    { ...env, TURNSTILE_SITE_KEY: '1x00000000000000000000AA' },
    { ...env, TURNSTILE_SECRET_KEY: '1x0000000000000000000000000000000AA' },
  ])('rejects missing or test credentials %#', async (keys) => {
    const send = vi.fn();
    expect(widgetKey(keys)).toBeNull();
    expect(await verifyTurnstile('token', 'unknown', keys, send)).toBe(false);
    expect(send).not.toHaveBeenCalled();
  });

  it('uses the existing public site key only with a configured secret', () => {
    expect(widgetKey({ TURNSTILE_SECRET_KEY: 'secret' })).toBe('0x4AAAAAAGw-3t48nSUKSfLj');
    expect(widgetKey({})).toBeNull();
  });

  it.each([undefined, '', 'x'.repeat(2049)])('rejects unusable token %#', async token => {
    const send = vi.fn();
    expect(await verifyTurnstile(token, 'unknown', env, send)).toBe(false);
    expect(send).not.toHaveBeenCalled();
  });

  it('checks the token against the configured server secret', async () => {
    const send = vi.fn<typeof fetch>().mockResolvedValue(Response.json(valid));
    expect(widgetKey(env)).toBe('public-key');
    expect(await verifyTurnstile('token', '192.0.2.1', env, send)).toBe(true);
    const [url, init] = send.mock.calls[0];
    expect(url).toBe('https://challenges.cloudflare.com/turnstile/v0/siteverify');
    expect(init?.method).toBe('POST');
    expect(Object.fromEntries(init?.body as URLSearchParams)).toEqual({
      response: 'token', remoteip: '192.0.2.1', secret: 'private-key',
    });
  });

  it.each([
    { success: false }, { success: true }, { ...valid, action: 'login' },
    { ...valid, hostname: 'other.example' },
  ])('rejects mismatched verification %#', async result => {
    expect(await verifyTurnstile('token', 'unknown', env, async () => Response.json(result))).toBe(false);
  });

  it('fails closed on errors', async () => {
    for (const send of [
      async () => Response.json(valid, { status: 503 }),
      async () => new Response('invalid'),
      async () => Response.json(null),
      async () => { throw new Error('timeout'); },
    ]) expect(await verifyTurnstile('token', 'unknown', env, send)).toBe(false);
  });
});
