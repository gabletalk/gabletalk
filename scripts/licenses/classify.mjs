// License classification: permissive licenses are allowed, MPL-2.0 only unmodified, CC-BY needs a
// written review in allowlist.yaml, copyleft / source-available / non-commercial licenses are forbidden.
// No dependencies.

const ALLOWED = new Set([
  'MIT', 'BSD-2-CLAUSE', 'BSD-3-CLAUSE', 'APACHE-2.0', 'ISC', 'ZLIB', '0BSD', 'POSTGRESQL',
  'UNLICENSE', 'CC0-1.0', 'OFL-1.1', 'PUBLIC DOMAIN', 'BLUEOAK-1.0.0', 'PYTHON-2.0', 'BSD',
]);
const CONDITIONAL = new Set(['MPL-2.0']); // use unmodified
const REVIEW = new Set(['CC-BY-4.0', 'CC-BY-3.0']); // needs a written review in allowlist.yaml
const FORBIDDEN = /^(A?GPL|LGPL|SSPL|RSAL|BUSL|ELASTIC|COMMONS-CLAUSE|BUSINESS SOURCE)|NON-?COMMERCIAL|\bELv2\b|CC-BY-NC|SEE LICENSE|PolyForm/i;

// Returns "allowed" | "conditional" | "review" | "forbidden" | "unknown".
export function classifyOne(id) {
  const s = id.trim().replace(/^\(|\)$/g, '').toUpperCase().replace(/\+$/, '').replace(/-ONLY$|-OR-LATER$/, '');
  if (!s) return 'unknown';
  if (/^(A?GPL|LGPL|SSPL|RSAL|BUSL|ELASTIC|COMMONS-CLAUSE)/.test(s) || FORBIDDEN.test(id)) {
    return /^SEE LICENSE/.test(s) ? 'unknown' : 'forbidden';
  }
  if (ALLOWED.has(s)) return 'allowed';
  if (CONDITIONAL.has(s)) return 'conditional';
  if (REVIEW.has(s)) return 'review';
  return 'unknown';
}

const RANK = { allowed: 0, conditional: 1, review: 2, unknown: 3, forbidden: 4 };
const worst = (a, b) => (RANK[a] >= RANK[b] ? a : b);
const best = (a, b) => (RANK[a] <= RANK[b] ? a : b);

// SPDX expression: "A OR B" lets us choose the better one; "A AND B" needs both. Parentheses are
// handled one level deep, which covers real-world package metadata.
export function classify(expr) {
  const e = String(expr || '').trim();
  if (!e) return 'unknown';
  const andParts = splitTop(e, 'AND');
  if (andParts.length > 1) return andParts.map(classify).reduce(worst);
  const orParts = splitTop(e, 'OR');
  if (orParts.length > 1) return orParts.map(classify).reduce(best);
  if (e.startsWith('(') && e.endsWith(')')) return classify(e.slice(1, -1));
  return classifyOne(e);
}

function splitTop(e, op) {
  const parts = []; let depth = 0; let cur = '';
  for (const tok of e.split(/(\s+|\(|\))/)) {
    if (tok === '(') depth++;
    if (tok === ')') depth--;
    if (depth === 0 && tok.toUpperCase() === op) { parts.push(cur.trim()); cur = ''; } else cur += tok;
  }
  parts.push(cur.trim());
  return parts.filter(Boolean);
}

// Guess an SPDX id from the text of a LICENSE file (used for Go modules).
export function detectFromText(text) {
  const t = text.replace(/\s+/g, ' ');
  const has = (s) => t.includes(s);
  if (has('GNU AFFERO GENERAL PUBLIC LICENSE')) return 'AGPL-3.0';
  if (has('GNU LESSER GENERAL PUBLIC LICENSE')) return 'LGPL';
  if (has('GNU GENERAL PUBLIC LICENSE')) return 'GPL';
  if (has('Server Side Public License')) return 'SSPL-1.0';
  if (has('Business Source License')) return 'BUSL-1.1';
  if (has('Commons Clause')) return 'Commons-Clause';
  if (/non-?commercial/i.test(t)) return 'NON-COMMERCIAL';
  if (has('Mozilla Public License Version 2.0')) return 'MPL-2.0';
  if (has('Apache License') && has('Version 2.0')) return 'Apache-2.0';
  if (has('Permission is hereby granted, free of charge')) return 'MIT';
  if (has('Redistribution and use in source and binary forms')) {
    return has('Neither the name') || has('endorse or promote') ? 'BSD-3-Clause' : 'BSD-2-Clause';
  }
  // ISC: both the current ("and/or") and the original ("and") wording.
  if (/Permission to use, copy, modify, and(\/or)? distribute this software for any purpose/.test(t)) return 'ISC';
  if (has('This is free and unencumbered software released into the public domain')) return 'Unlicense';
  if (has('Creative Commons') && has('CC0')) return 'CC0-1.0';
  if (has('Zlib') || has('This software is provided \'as-is\'')) return 'Zlib';
  if (has('PostgreSQL License') || has('Permission to use, copy, modify, and distribute this software and its documentation for any purpose, without fee')) return 'PostgreSQL';
  return '';
}
