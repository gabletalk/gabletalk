// Renders openapi.yaml as the buyer-facing API reference (docs/buyer/api-reference.md).
// `node gen-reference.mjs` writes it; check-generated.mjs fails when it is out of date.
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parse } from 'yaml';

const here = dirname(fileURLToPath(import.meta.url));
export const OUT = join(here, '../../docs/buyer/api-reference.md');
export const METHODS = ['get', 'post', 'put', 'patch', 'delete'];

/** Internal design-document references mean nothing to a buyer. */
export const clean = (s) => String(s ?? '')
  .replace(/\s*\((?:see )?ADR-\d{4}(?: §\d+)?(?:[;,][^)]*)?\)/g, '')
  .replace(/[;,]\s*ADR-\d{4}(?: §\d+)?/g, '')
  .replace(/ written by httpx\.WriteError/g, '')
  .replace(/\s+/g, ' ')
  .trim();
const cell = (s) => clean(s).replace(/\|/g, '\\|');
export const anchor = (name) => name.toLowerCase().replace(/[^a-z0-9 -]/g, '').replace(/ /g, '-');
const refName = (ref) => ref.split('/').pop();

/** Link to a named schema: in this document unless [link] says otherwise. */
const localLink = (name) => `#${anchor(name)}`;

/** The rendering helpers, with schema links made by [link] (a module's reference links core schemas to the core document). */
export function renderer(link = localLink) {
  function typeOf(s) {
    if (!s) return '';
    if (s.$ref) return `[${refName(s.$ref)}](${link(refName(s.$ref))})`;
    const n = s.nullable ? ' \\| null' : '';
    if (s.allOf?.length === 1) return typeOf(s.allOf[0]) + n;
    if (s.allOf) return s.allOf.filter((x) => x.$ref).map(typeOf).join(' + ') + n;
    if (s.oneOf || s.anyOf) return (s.oneOf ?? s.anyOf).map(typeOf).join(' or ') + n;
    if (s.type === 'array') return `${typeOf(s.items)}[]${n}`;
    let t = s.type ?? 'object';
    if (s.format) t += ` (${s.format})`;
    if (s.enum) t += `: ${s.enum.filter((v) => v !== null).map((v) => `\`${v}\``).join(', ')}`;
    return t + n;
  }

  /** Rows of a field table; inline objects are listed with dotted names. */
  function fieldRows(s, prefix = '', depth = 0) {
    if (!s) return [];
    if (s.allOf) return s.allOf.filter((x) => !x.$ref).flatMap((x) => fieldRows(x, prefix, depth)); // referenced parts are linked, not repeated
    const props = s.properties ?? {};
    const req = new Set(s.required ?? []);
    const rows = [];
    for (const [name, p] of Object.entries(props)) {
      const full = prefix + name;
      rows.push(`| \`${full}\` | ${typeOf(p)} | ${req.has(name) ? 'yes' : ''} | ${cell(p.description)} |`);
      const inner = p.type === 'array' ? p.items : p;
      if (depth < 3 && inner && !inner.$ref && inner.properties) rows.push(...fieldRows(inner, `${full}${p.type === 'array' ? '[]' : ''}.`, depth + 1));
    }
    return rows;
  }

  function fieldTable(s) {
    const rows = fieldRows(s);
    if (!rows.length) return '';
    return ['| Field | Type | Required | Description |', '|---|---|---|---|', ...rows].join('\n');
  }

  /** A body or response schema: a link when it is a named schema, else its fields. */
  function schemaBlock(s) {
    if (!s) return '';
    if (s.$ref || s.type === 'array' || (!s.properties && !s.allOf) || (s.allOf && !fieldRows(s).length)) return `Type: ${typeOf(s)}`;
    return fieldTable(s);
  }

  const jsonSchema = (content) => content?.['application/json']?.schema ?? null;

  function auth(op, spec) {
    const sec = op.security ?? spec.security;
    if (Array.isArray(sec) && sec.length === 0) return 'none';
    const bot = op['x-bot-scope'];
    const who = bot === undefined ? 'signed-in user; bot tokens may not call it' : bot === 'any' ? 'signed-in user or any bot token' : `signed-in user, or a bot token with ${bot.split(', ').map((x) => `\`${x}\``).join(' and ')}`;
    return who;
  }

  function operation(path, method, op, spec) {
    const out = [`### \`${method.toUpperCase()} ${path}\``, ''];
    if (op.summary) out.push(`**${clean(op.summary)}**`, '');
    if (op.description) out.push(clean(op.description), '');
    out.push(`Authentication: ${auth(op, spec)}.`, '');
    const params = op.parameters ?? [];
    if (params.length) {
      out.push('| Parameter | In | Required | Description |', '|---|---|---|---|');
      for (const p of params) out.push(`| \`${p.name}\` | ${p.in} | ${p.required ? 'yes' : ''} | ${cell(p.description)} |`);
      out.push('');
    }
    const body = op.requestBody && (jsonSchema(op.requestBody.content) ?? (op.requestBody.content && Object.keys(op.requestBody.content)[0]));
    if (body) {
      out.push('Request body:', '');
      out.push(typeof body === 'string' ? `\`${body}\`` : schemaBlock(body), '');
    }
    const responses = Object.entries(op.responses ?? {});
    const ok = responses.filter(([c]) => /^[23]/.test(c));
    for (const [code, r] of ok) {
      const s = jsonSchema(r.content);
      out.push(`Response ${code}${s ? ':' : ` — ${cell(r.description)}`}`, '');
      if (s) out.push(schemaBlock(s), '');
    }
    const errs = responses.filter(([c]) => /^[45]/.test(c) && !['401', '500'].includes(c));
    if (errs.length) {
      out.push('Errors:', '');
      for (const [code, r] of errs) out.push(`- ${code}: ${clean(r.description)}`);
      out.push('');
    }
    return out.join('\n');
  }

  /** A named schema: its description, the schemas it extends, its fields. */
  function schemaSection(name, s) {
    const out = [`### ${name}`, ''];
    if (s.description) out.push(clean(s.description), '');
    const bases = (s.allOf ?? []).filter((x) => x.$ref);
    if (bases.length) out.push(`Includes every field of ${bases.map(typeOf).join(' and ')}.`, '');
    const t = fieldTable(s);
    if (t) out.push(t, '');
    else if (!bases.length) out.push(`Type: ${typeOf(s)}`, '');
    return out.join('\n');
  }

  return { typeOf, fieldTable, schemaBlock, operation, schemaSection };
}

const { operation, schemaSection } = renderer();

export function render(spec) {
  const byTag = new Map((spec.tags ?? []).map((t) => [t.name, []]));
  for (const [path, item] of Object.entries(spec.paths)) {
    for (const m of METHODS) {
      const op = item[m];
      if (!op) continue;
      const tag = op.tags?.[0] ?? 'other';
      if (!byTag.has(tag)) byTag.set(tag, []);
      byTag.get(tag).push([path, m, op]);
    }
  }
  const tagInfo = Object.fromEntries((spec.tags ?? []).map((t) => [t.name, t.description]));
  const paras = String(spec.info?.description ?? '').split('\n\n').slice(1).map((p) => clean(p).replace(/^Conventions: /, '')); // the first paragraph is about the source tree
  const out = [
    '# API reference',
    '',
    '<!-- Generated from packages/protocol/openapi.yaml by `pnpm --filter @app/protocol reference`. Do not edit by hand. -->',
    '',
    'The HTTP API of the server, under `/api/v1` on your own domain. The machine-readable description is `packages/protocol/openapi.yaml` (OpenAPI 3.0); the server\'s integration tests check every request and response against it. For a working bot that receives events and answers a slash command, see `examples/bot/`.',
    '',
    '## Conventions',
    '',
    ...paras.flatMap((p) => [p, '']),
    'Errors use one envelope: `{"error": {"code": "UPPER_SNAKE", "message": "...", "request_id": "...", "details": {...}}}`. Depend on `code` only; `message` is English text for developers. Every endpoint can also answer 401 (`UNAUTHENTICATED`, `SESSION_EXPIRED`), 429 (`RATE_LIMITED`) and 500 (`INTERNAL`); those are not repeated below.',
    '',
    '## Bot tokens and signatures',
    '',
    'An admin creates a bot account and issues it tokens with scopes. A bot token (`Authorization: Bearer bot_...`) may call only the endpoints marked with a scope below; any other endpoint answers 403 `BOT_FORBIDDEN`, and a token without the needed scope gets 403 `SCOPE_REQUIRED` with `details.scope`. Bots see only the conversations they are members of. A bot token with `conversations:read` and `messages:read` can also open the WebSocket (`GET /ws`) to receive the events of those conversations without exposing an address of its own.',
    '',
    'Outbound events (see `BotEvent`) and slash command calls (see `SlashCommandInvocation`) are signed: `X-Signature: v1=<hex>` where `<hex>` is HMAC-SHA256 of `v1:<X-Signature-Timestamp>:<raw body>` with the secret shown when the subscription or command was created. Reject timestamps more than 5 minutes away from your clock and compare signatures in constant time.',
    '',
    '## Contents',
    '',
  ];
  for (const [tag, ops] of byTag) if (ops.length) out.push(`- [${tag}](#${anchor(tag)}) (${ops.length})`);
  out.push('- [Schemas](#schemas)', '');
  for (const [tag, ops] of byTag) {
    if (!ops.length) continue;
    out.push(`## ${tag}`, '');
    if (tagInfo[tag]) out.push(clean(tagInfo[tag]), '');
    for (const [path, m, op] of ops) out.push(operation(path, m, op, spec));
  }
  out.push('## Schemas', '');
  for (const [name, s] of Object.entries(spec.components?.schemas ?? {})) out.push(schemaSection(name, s));
  return out.join('\n').replace(/\n{3,}/g, '\n\n').trimEnd() + '\n';
}

export const load = () => parse(readFileSync(join(here, 'openapi.yaml'), 'utf8'));

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  writeFileSync(OUT, render(load()));
  console.log(`wrote ${OUT}`);
}
