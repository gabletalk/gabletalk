import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, dirname } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { classify, detectFromText } from './classify.mjs';
import { evaluate, parseAllowlist, stricterLicense } from './check.mjs';

const here = dirname(fileURLToPath(import.meta.url));

test('classify', () => {
  assert.equal(classify('MIT'), 'allowed');
  assert.equal(classify('(MIT OR Apache-2.0)'), 'allowed');
  assert.equal(classify('AGPL-3.0-only'), 'forbidden');
  assert.equal(classify('GPL-3.0-or-later'), 'forbidden');
  assert.equal(classify('MIT OR GPL-3.0'), 'allowed');
  assert.equal(classify('MIT AND GPL-3.0'), 'forbidden');
  assert.equal(classify('BUSL-1.1'), 'forbidden');
  assert.equal(classify('SSPL-1.0'), 'forbidden');
  assert.equal(classify('MPL-2.0'), 'conditional');
  assert.equal(classify('CC-BY-4.0'), 'review');
  assert.equal(classify(''), 'unknown');
  assert.equal(classify('SomethingOdd'), 'unknown');
});

test('detectFromText', () => {
  assert.equal(detectFromText('GNU AFFERO GENERAL PUBLIC LICENSE Version 3'), 'AGPL-3.0');
  assert.equal(detectFromText('Permission is hereby granted, free of charge, to any person'), 'MIT');
});

test('license file text overrides a permissive package.json field', () => {
  // remixicon >= 4.9.0: package.json still says Apache-2.0, the License file is a custom license.
  const remix = 'Remix Icon License v1.0\n2.1 Commercial and Non-Commercial Use\n3.2 Prohibited: Competing Icon Libraries';
  assert.equal(classify(stricterLicense('Apache-2.0', remix)), 'forbidden');
  assert.equal(stricterLicense('Apache-2.0', 'Apache License\nVersion 2.0, January 2004'), 'Apache-2.0');
  assert.equal(stricterLicense('MIT', ''), 'MIT');
  assert.equal(stricterLicense('MIT', 'some wording we do not recognise'), 'MIT');
});

test('allowlist waives dev-only but not forbidden "reviewed"', () => {
  const list = parseAllowlist('- ecosystem: npm\n  name: a\n  scope: dev-only\n  reason: tests\n- ecosystem: npm\n  name: b\n  scope: reviewed\n  reason: x\n');
  const comps = [
    { ecosystem: 'npm', name: 'a', version: '1', license: 'AGPL-3.0' },
    { ecosystem: 'npm', name: 'b', version: '1', license: 'AGPL-3.0' },
  ];
  const { failures } = evaluate(comps, list);
  assert.equal(failures.length, 1);
  assert.match(failures[0], /npm b@1/);
});

test('CLI exits non-zero for a fixture containing an AGPL dependency', () => {
  const dir = mkdtempSync(join(tmpdir(), 'lic-'));
  const bad = join(dir, 'bad.json');
  writeFileSync(bad, JSON.stringify([{ ecosystem: 'npm', name: 'fake-agpl', version: '1.0.0', license: 'AGPL-3.0' }]));
  const r = spawnSync('node', [join(here, 'check.mjs'), '--fixture', bad], { encoding: 'utf8' });
  assert.equal(r.status, 1);
  assert.match(r.stderr, /fake-agpl/);
  const good = join(dir, 'good.json');
  writeFileSync(good, JSON.stringify([{ ecosystem: 'npm', name: 'fine', version: '1.0.0', license: 'MIT' }]));
  execFileSync('node', [join(here, 'check.mjs'), '--fixture', good]);
});
