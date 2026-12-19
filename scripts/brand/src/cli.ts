import { existsSync, mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { BrandConfigError } from './config.js';
import { type BrandTarget, generate } from './generate.js';

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(process.argv[2] ?? join(here, '../../..'));

// Optional output targets: each runs only when its app and its generator module are present.
// The community edition has neither, so it generates the web and server files only.
const optional = [{ app: 'apps/mobile', module: 'mobile', exportName: 'mobileTarget' }];

async function loadTargets(): Promise<BrandTarget[]> {
  const targets: BrandTarget[] = [];
  for (const o of optional) {
    if (!existsSync(join(root, o.app)) || !existsSync(join(here, `${o.module}.ts`))) continue;
    const spec = `./${o.module}.js`; // a variable, so a checkout without the module still type-checks
    const mod = (await import(spec)) as Record<string, BrandTarget>;
    targets.push(mod[o.exportName]);
  }
  return targets;
}

try {
  const res = generate(root, await loadTargets());
  for (const [rel, content] of Object.entries(res.files)) {
    const abs = join(root, rel);
    mkdirSync(dirname(abs), { recursive: true });
    writeFileSync(abs, content);
    console.log(`wrote ${rel}`);
  }
  for (const w of res.warnings) console.warn(`warning: ${w}`);
} catch (err) {
  if (err instanceof BrandConfigError) {
    console.error(err.message);
    process.exit(1);
  }
  throw err;
}
