/**
 * Minimal ICU MessageFormat subset shared by every client:
 *   {name}                                   plain argument
 *   {count, plural, =0 {..} one {..} other {..}}   plural, `#` is the number
 * Anything else is treated as literal text. Keeping the subset small keeps the
 * packs convertible to Flutter ARB files without loss.
 */
export type Params = Record<string, string | number>;

type Node = string | { arg: string } | { arg: string; plural: Array<[string, Node[]]> } | { hash: true };

function parse(src: string, inPlural = false): Node[] {
  let i = 0;
  function seq(stopAtBrace: boolean): Node[] {
    const out: Node[] = [];
    let text = '';
    const flush = () => { if (text) { out.push(text); text = ''; } };
    while (i < src.length) {
      const c = src[i]!;
      if (c === '}' && stopAtBrace) break;
      if (c === '#' && inPlural && stopAtBrace) { flush(); out.push({ hash: true }); i++; continue; }
      if (c === '{') { flush(); i++; out.push(argument()); continue; }
      text += c; i++;
    }
    flush();
    return out;
  }
  function argument(): Node {
    const start = i;
    while (i < src.length && src[i] !== '}' && src[i] !== ',') i++;
    const arg = src.slice(start, i).trim();
    if (src[i] === '}') { i++; return { arg }; }
    i++; // comma
    const typeStart = i;
    while (i < src.length && src[i] !== ',') i++;
    const type = src.slice(typeStart, i).trim();
    i++;
    if (type !== 'plural') { while (i < src.length && src[i] !== '}') i++; i++; return { arg }; }
    const forms: Array<[string, Node[]]> = [];
    for (;;) {
      while (i < src.length && /\s/.test(src[i]!)) i++;
      if (src[i] === '}' || i >= src.length) { i++; break; }
      const ks = i;
      while (i < src.length && src[i] !== '{' && !/\s/.test(src[i]!)) i++;
      const key = src.slice(ks, i);
      while (i < src.length && src[i] !== '{') i++;
      i++;
      const saved = inPlural; inPlural = true;
      const body = seq(true);
      inPlural = saved;
      i++; // closing brace of the form
      forms.push([key, body]);
    }
    return { arg, plural: forms };
  }
  return seq(false);
}

const cache = new Map<string, Node[]>();

function render(nodes: Node[], params: Params, locale: string, hash?: number): string {
  let out = '';
  for (const n of nodes) {
    if (typeof n === 'string') out += n;
    else if ('hash' in n) out += new Intl.NumberFormat(locale).format(hash ?? 0);
    else if ('plural' in n) {
      const v = Number(params[n.arg] ?? 0);
      const exact = n.plural.find(([k]) => k === `=${v}`);
      const form = exact ?? n.plural.find(([k]) => k === new Intl.PluralRules(locale).select(v)) ?? n.plural.find(([k]) => k === 'other');
      if (form) out += render(form[1], params, locale, v);
    } else out += String(params[n.arg] ?? '');
  }
  return out;
}

export function format(message: string, params: Params = {}, locale = 'en'): string {
  if (!message.includes('{')) return message;
  let nodes = cache.get(message);
  if (!nodes) cache.set(message, (nodes = parse(message)));
  return render(nodes, params, locale);
}

/** Argument names used by a message (including plural selectors), for tooling and tests. */
export function argNames(message: string): string[] {
  const names = new Set<string>();
  const walk = (ns: Node[]) => { for (const n of ns) if (typeof n !== 'string' && 'arg' in n) { names.add(n.arg); if ('plural' in n) n.plural.forEach(([, b]) => walk(b)); } };
  walk(parse(message));
  return [...names].sort();
}
