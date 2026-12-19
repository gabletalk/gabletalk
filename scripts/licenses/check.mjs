#!/usr/bin/env node
// License gate. Scans Go modules, npm, Dart/Flutter and the app's Android production dependencies, classifies each license
// with the rules in classify.mjs, exits non-zero on anything forbidden, unknown or unreviewed.
//
//   node scripts/licenses/check.mjs                  # check only
//   node scripts/licenses/check.mjs --write          # also write THIRD_PARTY_LICENSES.md
//   node scripts/licenses/check.mjs --fixture f.json # use a list of {ecosystem,name,version,license} (tests)
//
// The pub scan needs Flutter (`flutter` on PATH, or FLUTTER=/path/to/flutter) and `flutter pub get`
// in apps/mobile. Without apps/mobile/pubspec.lock (the community edition has no mobile app) it is skipped.
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { classify, detectFromText } from './classify.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, '..', '..');

// Tiny parser for allowlist.yaml: a list of flat "key: value" entries.
export function parseAllowlist(text) {
  const entries = []; let cur = null;
  for (const raw of text.split('\n')) {
    const line = raw.replace(/\s+#.*$/, '').trimEnd();
    if (!line.trim() || line.trim().startsWith('#')) continue;
    const m = line.match(/^(\s*-\s+|\s*)([a-z_]+):\s*(.*)$/);
    if (!m) throw new Error(`allowlist.yaml: cannot parse line: ${raw}`);
    if (m[1].includes("-")) { cur = {}; entries.push(cur); }
    if (!cur) throw new Error('allowlist.yaml: key before first "- " entry');
    cur[m[2]] = m[3].replace(/^["']|["']$/g, '');
  }
  for (const e of entries) {
    if (!e.name || !e.ecosystem || !e.scope || !e.reason) throw new Error(`allowlist.yaml: entry needs ecosystem, name, scope, reason: ${JSON.stringify(e)}`);
    if (!['dev-only', 'build-only', 'reviewed'].includes(e.scope)) throw new Error(`allowlist.yaml: bad scope for ${e.name}`);
  }
  return entries;
}

// Decide pass/fail for a list of components. Returns { rows, failures }.
export function evaluate(components, allowlist) {
  const rows = []; const failures = [];
  for (const c of components) {
    const cls = classify(c.license);
    const waiver = allowlist.find((a) => a.ecosystem === c.ecosystem && a.name === c.name && (!a.version || a.version === c.version));
    let status = cls === 'allowed' || cls === 'conditional' ? 'ok' : 'fail';
    let note = cls === 'conditional' ? 'MPL-2.0: use unmodified' : '';
    if (waiver) {
      if (cls === 'forbidden' && waiver.scope === 'reviewed') {
        note = 'forbidden license cannot be waived as "reviewed"';
      } else { status = 'ok'; note = `${waiver.scope}: ${waiver.reason}`; }
    }
    rows.push({ ...c, status, note, class: cls });
    if (status === 'fail') failures.push(`${c.ecosystem} ${c.name}@${c.version}: ${c.license || '(no license found)'} [${cls}] ${note}`);
  }
  return { rows, failures };
}

function goComponents() {
  const dir = join(root, 'server');
  if (!existsSync(join(dir, 'go.mod'))) return [];
  // Only modules linked into the shipped binary (not the whole module graph, and not test-only deps):
  // golang-migrate's go.mod, for example, lists database drivers this build never compiles in.
  const fmt = '{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{with .Replace}}{{.Dir}}{{else}}{{.Dir}}{{end}}{{end}}{{end}}';
  // The commercial build (when this checkout has its modules) links more modules than the community one.
  const tags = existsSync(join(dir, 'internal', 'commercial')) ? ['-tags', 'commercial'] : [];
  const out = execFileSync('go', ['list', '-deps', ...tags, '-f', fmt, './cmd/app'], { cwd: dir, encoding: 'utf8', maxBuffer: 1 << 28 });
  const seen = new Set();
  const mods = [];
  for (const line of out.split('\n')) {
    if (!line.trim() || seen.has(line)) continue;
    seen.add(line);
    const [Path, Version, Dir] = line.split('\t');
    mods.push({ Path, Version, Dir });
  }
  const res = [];
  for (const m of mods) {
    if (!m.Dir) { res.push({ ecosystem: 'go', name: m.Path, version: m.Version, license: '', text: '' }); continue; }
    const file = readdirSync(m.Dir).find((f) => /^(LICENSE|LICENCE|COPYING|UNLICENSE)/i.test(f));
    const text = file ? readFileSync(join(m.Dir, file), 'utf8') : '';
    res.push({ ecosystem: 'go', name: m.Path, version: m.Version, license: detectFromText(text), text });
  }
  return res;
}

// The package.json license field is not always the whole story: remixicon kept "Apache-2.0" there after
// switching its LICENSE file to a custom license (4.9.0). When the license file reads as something not
// allowed, take that stricter reading.
export function stricterLicense(declared, fileText) {
  if (!fileText) return declared;
  const detected = detectFromText(fileText);
  if (detected && classify(detected) !== 'allowed' && classify(declared) === 'allowed') return detected;
  return declared;
}

function licenseFileText(dir) {
  try {
    const f = readdirSync(dir).find((n) => /^(licen[cs]e|copying)(\.(md|txt))?$/i.test(n));
    return f ? readFileSync(join(dir, f), 'utf8') : '';
  } catch { return ''; }
}

function npmComponents() {
  if (!existsSync(join(root, 'pnpm-lock.yaml'))) return [];
  const out = execFileSync('pnpm', ['licenses', 'list', '--prod', '--json'], { cwd: root, encoding: 'utf8', maxBuffer: 1 << 28 });
  const res = [];
  for (const [license, pkgs] of Object.entries(JSON.parse(out.trim().startsWith('{') ? out : '{}'))) {
    for (const p of pkgs) {
      for (const version of p.versions ?? [p.version]) {
        let declared = license;
        // Cross-check against the package.json license field.
        for (const path of p.paths ?? []) {
          try {
            const pj = JSON.parse(readFileSync(join(path, 'package.json'), 'utf8'));
            const f = typeof pj.license === 'string' ? pj.license : pj.license?.type ?? (pj.licenses ?? []).map((l) => l.type).join(' OR ');
            if (f && classify(f) !== 'allowed' && classify(license) === 'allowed') declared = f; // keep the stricter reading
            declared = stricterLicense(declared, licenseFileText(path));
            break;
          } catch { /* ignore */ }
        }
        res.push({ ecosystem: 'npm', name: p.name, version, license: declared, text: '' });
      }
    }
  }
  return res;
}

function pubComponents() {
  const dir = join(root, 'apps', 'mobile');
  if (!existsSync(join(dir, 'pubspec.lock'))) return [];
  const flutter = process.env.FLUTTER || 'flutter';
  let out;
  try {
    out = execFileSync(flutter, ['pub', 'deps', '--json'], { cwd: dir, encoding: 'utf8', maxBuffer: 1 << 28, stdio: ['ignore', 'pipe', 'pipe'] });
  } catch (e) {
    throw new Error(`pub: could not run "${flutter} pub deps --json" in apps/mobile (${e.message.split('\n')[0]}). Install Flutter or set FLUTTER.`);
  }
  const graph = JSON.parse(out.slice(out.indexOf('{')));
  const byName = new Map(graph.packages.map((p) => [p.name, p]));
  // Production closure: the root's non-dev dependencies and everything they depend on.
  const rootPkg = byName.get(graph.root);
  const seen = new Set();
  const queue = [...(rootPkg.directDependencies ?? [])];
  while (queue.length) {
    const n = queue.shift();
    if (seen.has(n)) continue;
    seen.add(n);
    queue.push(...(byName.get(n)?.dependencies ?? []));
  }
  const config = JSON.parse(readFileSync(join(dir, '.dart_tool', 'package_config.json'), 'utf8'));
  const rootUri = new Map(config.packages.map((p) => [p.name, p.rootUri]));
  const res = [];
  for (const n of [...seen].sort()) {
    const p = byName.get(n);
    // sdk: the Flutter SDK itself (BSD-3-Clause, listed below); path: this repository's own packages.
    if (!p || p.source !== 'hosted') continue;
    const uri = rootUri.get(n) ?? '';
    const pkgDir = uri.startsWith('file://') ? fileURLToPath(uri) : resolve(dir, '.dart_tool', uri);
    const file = existsSync(pkgDir) ? readdirSync(pkgDir).find((f) => /^(LICENSE|LICENCE|COPYING|UNLICENSE)/i.test(f)) : undefined;
    const text = file ? readFileSync(join(pkgDir, file), 'utf8') : '';
    res.push({ ecosystem: 'pub', name: n, version: p.version, license: detectFromText(text), text: '' });
  }
  res.push({ ecosystem: 'pub', name: 'flutter (SDK)', version: graph.sdks?.find((x) => x.name === 'Flutter')?.version ?? '', license: 'BSD-3-Clause', text: '' });
  return res;
}

// Android libraries the mobile app adds on top of the Flutter SDK, as listed by
// apps/mobile/tool/android_licenses.mjs from their Maven POMs. Absent in the community edition.
function mavenComponents() {
  const f = join(root, 'apps', 'mobile', 'android', 'native-dependencies.json');
  if (!existsSync(f)) return [];
  return JSON.parse(readFileSync(f, 'utf8')).dependencies.map((d) => ({ ecosystem: 'maven', name: d.name, version: d.version, license: d.license, text: '' }));
}

function markdown(rows) {
  const lines = ['# Third-party licenses', '', 'Generated by `scripts/licenses/check.mjs --write`. Do not edit by hand.', '',
    '| Ecosystem | Package | Version | License | Note |', '|---|---|---|---|---|'];
  for (const r of rows) lines.push(`| ${r.ecosystem} | ${r.name} | ${r.version} | ${r.license || 'unknown'} | ${r.note} |`);
  const texts = rows.filter((r) => r.text);
  if (texts.length) {
    lines.push('', '## License texts (Go modules)', '');
    for (const r of texts) lines.push(`### ${r.name} ${r.version}`, '', '```', r.text.trim(), '```', '');
  }
  return lines.join('\n') + '\n';
}

function main() {
  const args = process.argv.slice(2);
  const fx = args.indexOf('--fixture');
  const components = fx >= 0 ? JSON.parse(readFileSync(args[fx + 1], 'utf8')) : [...goComponents(), ...npmComponents(), ...pubComponents(), ...mavenComponents()];
  const allowlist = parseAllowlist(readFileSync(join(here, 'allowlist.yaml'), 'utf8'));
  // entries for the commercial edition's own code, absent from the community export
  const extra = join(here, 'allowlist-commercial.yaml');
  if (existsSync(extra)) allowlist.push(...parseAllowlist(readFileSync(extra, 'utf8')));
  const { rows, failures } = evaluate(components, allowlist);
  console.log(`Checked ${rows.length} dependencies.`);
  if (args.includes('--write')) {
    writeFileSync(join(root, 'THIRD_PARTY_LICENSES.md'), markdown(rows));
    console.log('Wrote THIRD_PARTY_LICENSES.md');
  }
  if (failures.length) {
    console.error('\nLicense check FAILED:\n' + failures.map((f) => '  - ' + f).join('\n'));
    console.error('\nFix the dependency, or (dev/build-only, or human-reviewed) add it to scripts/licenses/allowlist.yaml with a reason.');
    process.exit(1);
  }
  console.log('License check passed.');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) main();
