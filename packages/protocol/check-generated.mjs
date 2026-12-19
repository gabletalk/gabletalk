// Fails when generated/api.d.ts or the buyer API reference (docs/buyer/api-reference*.md) is out of date with the
// OpenAPI files (run `pnpm generate`). The commercial modules' reference is checked only where their files exist.
import { execFileSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { OUT, load, render } from './gen-reference.mjs';

const dir = mkdtempSync(join(tmpdir(), 'protocol-'));
try {
  const out = join(dir, 'api.d.ts');
  execFileSync('pnpm', ['exec', 'openapi-typescript', 'openapi.yaml', '-o', out], { stdio: 'ignore' });
  if (readFileSync(out, 'utf8') !== readFileSync('generated/api.d.ts', 'utf8')) {
    console.error('generated/api.d.ts is out of date: run `pnpm --filter @app/protocol generate` and commit the result.');
    process.exit(1);
  }
  console.log('generated/api.d.ts is up to date.');
  if (render(load()) !== readFileSync(OUT, 'utf8')) {
    console.error('docs/buyer/api-reference.md is out of date: run `pnpm --filter @app/protocol reference` and commit the result.');
    process.exit(1);
  }
  console.log('docs/buyer/api-reference.md is up to date.');
  if (existsSync('commercial/gen-reference.mjs')) {
    const mod = await import('./commercial/gen-reference.mjs');
    if (mod.render(load(), mod.loadModules()) !== readFileSync(mod.OUT, 'utf8')) {
      console.error('docs/buyer/api-reference-commercial.md is out of date: run `pnpm --filter @app/protocol reference` and commit the result.');
      process.exit(1);
    }
    console.log('docs/buyer/api-reference-commercial.md is up to date.');
  }
} finally {
  rmSync(dir, { recursive: true, force: true });
}
