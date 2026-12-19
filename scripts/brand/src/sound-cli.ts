// Writes the default notification sound to branding/notify.wav (see sound.ts).
import { writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { notifySoundWav } from './sound.js';

const root = resolve(process.argv[2] ?? join(dirname(fileURLToPath(import.meta.url)), '../../..'));
writeFileSync(join(root, 'branding/notify.wav'), notifySoundWav());
console.log('wrote branding/notify.wav; run `pnpm brand` to copy it into the apps');
