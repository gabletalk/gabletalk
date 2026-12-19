import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { PG_CONTAINER, S3_CONTAINER, STATE_FILE } from './global-setup';

export default async function globalTeardown() {
  if (existsSync(STATE_FILE)) {
    const { pids } = JSON.parse(readFileSync(STATE_FILE, 'utf8')) as { pids: number[] };
    // Each process was started detached as its own group leader: stop the whole group.
    for (const pid of pids) { try { process.kill(-pid, 'SIGTERM'); } catch { /* already gone */ } }
  }
  for (const c of [PG_CONTAINER, S3_CONTAINER]) {
    try { execFileSync('docker', ['rm', '-f', c], { stdio: 'ignore' }); } catch { /* not running */ }
  }
}
