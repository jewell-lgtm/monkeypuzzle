import { widgetKey, SIGNUP_ACTION } from '../../lib/turnstile';

// A prerendered form can pick up rotated keys without rebuilding the image.
export const prerender = false;
export function GET() {
  return Response.json({ siteKey: widgetKey(), action: SIGNUP_ACTION }, {
    headers: { 'Cache-Control': 'no-store' },
  });
}
