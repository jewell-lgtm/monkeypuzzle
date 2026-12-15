// Public widget identifier. Only the server has the corresponding secret.
const SIGNUP_SITE_KEY = '0x4AAAAAAGw-3t48nSUKSfLj';
const SITEVERIFY_URL = 'https://challenges.cloudflare.com/turnstile/v0/siteverify';
export const SIGNUP_ACTION = 'subscribe';

// Cloudflare reserves these patterns for dummy widgets and secrets.
// A missing or dummy pair must never turn off the signup gate.
export function widgetKey(env: NodeJS.ProcessEnv = process.env): string | null {
  const key = (env.TURNSTILE_SITE_KEY ?? SIGNUP_SITE_KEY).trim();
  const secret = env.TURNSTILE_SECRET_KEY?.trim();
  const dummy = /^[123]x0{10,}/;
  if (!key || !secret || key === secret || dummy.test(key) || dummy.test(secret)) return null;
  return key;
}

export async function verifyTurnstile(
  token: string | undefined,
  remoteIp: string,
  env: NodeJS.ProcessEnv = process.env,
  fetchImpl: typeof fetch = fetch,
): Promise<boolean> {
  if (!widgetKey(env) || !token || token.length > 2048) return false;
  try {
    const body = new URLSearchParams({
      secret: env.TURNSTILE_SECRET_KEY!.trim(),
      response: token,
    });
    if (remoteIp !== 'unknown') body.set('remoteip', remoteIp);
    const res = await fetchImpl(SITEVERIFY_URL, {
      method: 'POST', body, signal: AbortSignal.timeout(8000),
    });
    if (!res.ok) return false;
    const data = await res.json() as { success?: boolean; action?: string; hostname?: string };
    return data?.success === true && data.action === SIGNUP_ACTION && data.hostname === 'monkeypuzzle.dev';
  } catch {
    return false;
  }
}
