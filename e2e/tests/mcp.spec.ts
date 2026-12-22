import { expect, test } from '@playwright/test';
import { createHash, randomBytes } from 'node:crypto';
import { signInOwner } from './helpers';

// MCP service, end to end: the owner turns AI apps on, an AI app registers,
// the employee approves it on the consent page, the app sends a message through /mcp, the
// message shows the label, and disconnecting ends its access.

const REDIRECT = 'http://127.0.0.1:47123/callback';

test('an AI app connects through OAuth, sends a labelled message and is disconnected', async ({ page }) => {
  await signInOwner(page);
  await page.waitForURL(/\/c\//);
  const channelId = new URL(page.url()).pathname.split('/')[2];

  // The owner turns AI apps on (read and act).
  await page.goto('/admin/ai-apps');
  await page.getByRole('combobox', { name: 'AI apps' }).selectOption('read_write');
  await page.getByRole('button', { name: 'Save' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Turn on' }).click();
  await expect(page.getByRole('combobox', { name: 'AI apps' })).toHaveValue('read_write');

  // An older client registers itself.
  const reg = await page.request.post('/oauth/register', { data: { client_name: 'E2E Assistant', redirect_uris: [REDIRECT] } });
  expect(reg.status()).toBe(201);
  const clientId = (await reg.json()).client_id as string;

  // The app sends the browser to the authorization endpoint; the employee approves.
  const verifier = randomBytes(32).toString('base64url');
  const challenge = createHash('sha256').update(verifier).digest('base64url');
  let callback = '';
  await page.route(`${REDIRECT}**`, (route) => { callback = route.request().url(); return route.fulfill({ body: 'ok' }); });
  const q = new URLSearchParams({ response_type: 'code', client_id: clientId, redirect_uri: REDIRECT, code_challenge: challenge,
    code_challenge_method: 'S256', scope: 'mcp:read mcp:write', state: 'e2e', resource: 'http://localhost:5174/mcp' });
  await page.goto(`/oauth/authorize?${q}`);
  await expect(page.getByRole('heading', { name: /E2E Assistant wants to access/ })).toBeVisible();
  await expect(page.getByText(/It can send messages/)).toBeVisible();
  await page.getByRole('button', { name: 'Allow' }).click();
  await expect.poll(() => callback).toContain('code=');
  const back = new URL(callback);
  expect(back.searchParams.get('state')).toBe('e2e');
  expect(back.searchParams.get('iss')).toBe('http://localhost:5174');

  const tok = await page.request.post('/oauth/token', { form: { grant_type: 'authorization_code', code: back.searchParams.get('code')!,
    redirect_uri: REDIRECT, code_verifier: verifier, client_id: clientId, resource: 'http://localhost:5174/mcp' } });
  expect(tok.status()).toBe(200);
  const access = (await tok.json()).access_token as string;

  const mcp = (method: string, params: unknown) => page.request.post('/mcp', {
    headers: { Authorization: `Bearer ${access}`, Accept: 'application/json, text/event-stream', 'Mcp-Protocol-Version': '2025-11-25' },
    data: { jsonrpc: '2.0', id: 1, method, params },
  });
  const sent = await mcp('tools/call', { name: 'send_message', arguments: { conversation_id: channelId, text: 'Summary from the e2e assistant' } });
  expect(sent.status()).toBe(200);
  expect((await sent.json()).result.isError ?? false).toBe(false);

  // Everyone sees who wrote it and through what.
  await page.goto(`/c/${channelId}`);
  await expect(page.getByText('Summary from the e2e assistant')).toBeVisible();
  await expect(page.getByText('Sent via E2E Assistant')).toBeVisible();

  // The employee sees the app and its activity, and disconnects it.
  await page.goto('/settings/ai-apps');
  await expect(page.getByText('E2E Assistant').first()).toBeVisible();
  await expect(page.getByRole('cell', { name: 'send_message' })).toBeVisible();
  await page.getByRole('button', { name: 'Disconnect' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Disconnect' }).click();
  await expect(page.getByText('No AI app is connected.')).toBeVisible();
  expect((await mcp('tools/list', {})).status()).toBe(401);

  // Off again for the other tests.
  await page.goto('/admin/ai-apps');
  await page.getByRole('combobox', { name: 'AI apps' }).selectOption('off');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('combobox', { name: 'AI apps' })).toHaveValue('off');
});
