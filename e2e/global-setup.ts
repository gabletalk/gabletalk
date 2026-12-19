import { execFileSync, spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { existsSync, mkdirSync, openSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

// Ports chosen to avoid the usual dev ports (5173, 8080, 5432).
export const PG_PORT = 55450;
export const API_PORT = 18090;
export const WEB_PORT = 5174;
export const PG_CONTAINER = 'e2e-postgres';
// S3-compatible store for the third-party storage test. Image: deploy/versions.env, or E2E_S3_IMAGE.
export const S3_CONTAINER = 'e2e-s3';
export const S3_PORT = 58350;
export const STATE_DIR = join(tmpdir(), 'app-e2e');
export const STATE_FILE = join(STATE_DIR, 'state.json');

const root = resolve(import.meta.dirname, '..');
const pgImage = process.env.E2E_PG_IMAGE ?? 'postgres:16-alpine';

async function waitFor(url: string, ms: number) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    try { if ((await fetch(url)).ok) return; } catch { /* not up yet */ }
    await new Promise((r) => setTimeout(r, 300));
  }
  throw new Error(`timed out waiting for ${url}`);
}

export default async function globalSetup() {
  mkdirSync(STATE_DIR, { recursive: true });
  const log = (name: string) => openSync(join(STATE_DIR, `${name}.log`), 'w');

  // 1. Throwaway database (removed by teardown; --rm also cleans up if the run is killed).
  execFileSync('docker', ['rm', '-f', PG_CONTAINER], { stdio: 'ignore' });
  const pgPassword = randomBytes(12).toString('hex');
  execFileSync('docker', ['run', '-d', '--rm', '--name', PG_CONTAINER, '-e', `POSTGRES_PASSWORD=${pgPassword}`, '-e', 'POSTGRES_DB=app',
    '-p', `127.0.0.1:${PG_PORT}:5432`, pgImage], { stdio: 'ignore' });
  for (let i = 0; ; i++) {
    try { execFileSync('docker', ['exec', PG_CONTAINER, 'pg_isready', '-U', 'postgres', '-d', 'app'], { stdio: 'ignore' }); break; } catch {
      if (i > 60) throw new Error('postgres did not start');
      await new Promise((r) => setTimeout(r, 500));
    }
  }
  await new Promise((r) => setTimeout(r, 1000));

  // 1b. S3-compatible store (SeaweedFS without identities accepts any signed request).
  execFileSync('docker', ['rm', '-f', S3_CONTAINER], { stdio: 'ignore' });
  const s3Image = process.env.E2E_S3_IMAGE ?? readFileSync(join(root, 'deploy/versions.env'), 'utf8').match(/^SEAWEEDFS_IMAGE=(.+)$/m)![1].trim();
  execFileSync('docker', ['run', '-d', '--rm', '--name', S3_CONTAINER, '-p', `127.0.0.1:${S3_PORT}:8333`, s3Image,
    'server', '-dir=/data', '-s3', '-s3.port=8333'], { stdio: 'ignore' });

  // 2. Server binary, migrations, owner.
  const bin = join(STATE_DIR, 'app');
  // commercial modules are compiled in when this checkout has them
  const tags = existsSync(join(root, 'server/internal/commercial')) ? 'commercial' : '';
  execFileSync('go', ['build', '-tags', tags, '-o', bin, './cmd/app'], { cwd: join(root, 'server'), stdio: 'inherit' });
  const env = {
    ...process.env,
    DATABASE_URL: `postgres://postgres:${pgPassword}@127.0.0.1:${PG_PORT}/app?sslmode=disable`,
    APP_PUBLIC_URL: `http://localhost:${WEB_PORT}`,
    DEV_ALLOWED_ORIGINS: `http://localhost:${WEB_PORT}`,
    APP_ENCRYPTION_KEY: randomBytes(32).toString('base64'),
    SESSION_SECRET: randomBytes(32).toString('hex'),
    COOKIE_SECURE: 'false',
    HTTP_ADDR: `127.0.0.1:${API_PORT}`,
    STORAGE_LOCAL_PATH: join(STATE_DIR, 'files'),
    LOG_LEVEL: 'warn',
  };
  execFileSync(bin, ['migrate'], { env, stdio: 'ignore' });
  const out = execFileSync(bin, ['admin', 'create-owner', '--email', 'owner@example.com'], { env, encoding: 'utf8' });
  const ownerPassword = out.trim().split('\n').pop()!.trim();

  // 3. Server and web client.
  const server = spawn(bin, ['serve'], { env, stdio: ['ignore', log('server'), log('server')], detached: true });
  // The production bundle behind `vite preview` (same proxy as dev): close to what ships,
  // and it doesn't collide with a developer's running `vite` dev server.
  execFileSync('pnpm', ['--filter', './apps/web', 'build'], { cwd: root, stdio: 'ignore' });
  const web = spawn('pnpm', ['--filter', './apps/web', 'exec', 'vite', 'preview', '--port', String(WEB_PORT), '--strictPort'], {
    cwd: root, env: { ...process.env, DEV_API_TARGET: `http://127.0.0.1:${API_PORT}` }, stdio: ['ignore', log('web'), log('web')], detached: true,
  });
  server.unref(); web.unref();
  // serverEnv and bin let a test run other `app` commands against this throwaway setup (demo.spec.ts)
  const serverEnv = Object.fromEntries(['DATABASE_URL', 'APP_PUBLIC_URL', 'DEV_ALLOWED_ORIGINS', 'APP_ENCRYPTION_KEY', 'SESSION_SECRET',
    'COOKIE_SECURE', 'HTTP_ADDR', 'STORAGE_LOCAL_PATH', 'LOG_LEVEL'].map((k) => [k, env[k as keyof typeof env]]));
  writeFileSync(STATE_FILE, JSON.stringify({ ownerPassword, pids: [server.pid, web.pid], bin, serverEnv }));
  await waitFor(`http://127.0.0.1:${API_PORT}/readyz`, 30_000);
  await waitFor(`http://localhost:${WEB_PORT}/`, 60_000);
  await waitFor(`http://127.0.0.1:${S3_PORT}/`, 60_000);
}
