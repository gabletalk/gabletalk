import hljs from 'highlight.js/lib/core';
import bash from 'highlight.js/lib/languages/bash';
import css from 'highlight.js/lib/languages/css';
import go from 'highlight.js/lib/languages/go';
import javascript from 'highlight.js/lib/languages/javascript';
import json from 'highlight.js/lib/languages/json';
import python from 'highlight.js/lib/languages/python';
import sql from 'highlight.js/lib/languages/sql';
import typescript from 'highlight.js/lib/languages/typescript';
import xml from 'highlight.js/lib/languages/xml';
import yaml from 'highlight.js/lib/languages/yaml';
import MarkdownIt from 'markdown-it';

for (const [n, l] of Object.entries({ bash, css, go, javascript, json, python, sql, typescript, xml, yaml })) hljs.registerLanguage(n, l);
hljs.registerAliases(['sh', 'shell'], { languageName: 'bash' });
hljs.registerAliases(['js', 'jsx'], { languageName: 'javascript' });
hljs.registerAliases(['ts', 'tsx'], { languageName: 'typescript' });
hljs.registerAliases(['html'], { languageName: 'xml' });
hljs.registerAliases(['yml'], { languageName: 'yaml' });
hljs.registerAliases(['py'], { languageName: 'python' });

export interface MdEnv { selfId?: string; copyLabel?: string; /** custom emoji, name -> same-origin image URL (M14-02) */ emoji?: Record<string, string> }

const md = new MarkdownIt({ html: false, linkify: true, breaks: true, typographer: false });
// Allow only safe protocols, plus our own mention: links.
const SAFE = /^(https?:|mailto:|mention:)/i;
md.validateLink = (url) => SAFE.test(url.trim());
md.disable(['table', 'heading', 'image', 'lheading', 'html_block', 'html_inline', 'reference']);

md.renderer.rules.fence = (tokens, idx, _o, env: MdEnv) => {
  const tok = tokens[idx];
  const lang = tok.info.trim().split(/\s+/)[0]?.toLowerCase() ?? '';
  const code = tok.content.replace(/\n$/, '');
  const body = lang && hljs.getLanguage(lang) ? hljs.highlight(code, { language: lang, ignoreIllegals: true }).value : md.utils.escapeHtml(code);
  // no label, no button: copied HTML (the clipboard) must not carry a button, nor an untranslated word
  const label = env?.copyLabel ? md.utils.escapeHtml(env.copyLabel) : '';
  const btn = label ? `<button type="button" class="code-copy" data-copy aria-label="${label}">${label}</button>` : '';
  return `<div class="code-block">${btn}<pre><code class="hljs${lang ? ` language-${md.utils.escapeHtml(lang)}` : ''}">${body}</code></pre></div>`;
};
md.renderer.rules.code_block = md.renderer.rules.fence;

const defaultLinkOpen = md.renderer.rules.link_open ?? ((t, i, o, _e, self) => self.renderToken(t, i, o));
md.renderer.rules.link_open = (tokens, idx, opts, env: MdEnv, self) => {
  const tok = tokens[idx];
  const href = tok.attrGet('href') ?? '';
  if (href.startsWith('mention:')) {
    const parts = href.split(':'); // mention:user:<id> | mention:channel | mention:here
    const me = parts[1] === 'user' && parts[2] === env?.selfId;
    tok.attrSet('class', `mention${me || parts[1] !== 'user' ? ' mention-me' : ''}`);
    tok.attrSet('data-mention', parts[1] ?? '');
    tok.attrSet('href', '#');
    tok.attrSet('role', 'text');
    return `<span class="${tok.attrGet('class')}" data-mention="${md.utils.escapeHtml(parts[1] ?? '')}"${parts[2] ? ` data-user-id="${md.utils.escapeHtml(parts[2])}"` : ''}>`;
  }
  tok.attrSet('target', '_blank');
  tok.attrSet('rel', 'noopener noreferrer nofollow');
  return defaultLinkOpen(tokens, idx, opts, env, self);
};
md.renderer.rules.link_close = (tokens, idx, opts, _env, self) => {
  // Find the matching open token to know whether it was a mention span.
  for (let i = idx - 1; i >= 0; i--) {
    if (tokens[i].type === 'link_open') return (tokens[i].attrGet('data-mention') ? '</span>' : self.renderToken(tokens, idx, opts));
  }
  return self.renderToken(tokens, idx, opts);
};

// ":name:" of an existing custom emoji becomes an image (M14-02). Runs on parsed text, so code spans, code
// blocks and link targets are left alone, and the composer's escapes are already resolved. The URL comes
// from the server's emoji list, never from the message.
md.core.ruler.after('text_join', 'custom_emoji', (state) => {
  const map = (state.env as MdEnv | undefined)?.emoji;
  if (!map) return;
  for (const blk of state.tokens) {
    if (blk.type !== 'inline' || !blk.children) continue;
    const out: typeof blk.children = [];
    for (const tok of blk.children) {
      if (tok.type !== 'text' || !tok.content.includes(':')) { out.push(tok); continue; }
      const re = /:([a-z0-9_-]{1,32}):/g;
      let last = 0;
      let m: RegExpExecArray | null;
      const text = (s: string) => { const t = new state.Token('text', '', 0); t.content = s; out.push(t); };
      while ((m = re.exec(tok.content))) {
        const url = map[m[1]];
        if (!url || !url.startsWith('/')) { re.lastIndex = m.index + 1; continue; }
        if (m.index > last) text(tok.content.slice(last, m.index));
        const img = new state.Token('html_inline', '', 0);
        const label = md.utils.escapeHtml(`:${m[1]}:`);
        img.content = `<img class="cemoji" src="${md.utils.escapeHtml(url)}" alt="${label}" title="${label}" draggable="false">`;
        out.push(img);
        last = re.lastIndex;
      }
      if (last === 0) { out.push(tok); continue; }
      if (last < tok.content.length) text(tok.content.slice(last));
    }
    blk.children = out;
  }
});

/** Render the message Markdown subset to safe HTML (raw HTML is disabled). */
export function renderMarkdown(src: string, env: MdEnv = {}): string {
  return md.render(src, env);
}

/**
 * Put an inline marker (the "edited" label) at the end of the last line of text, so it does not drop
 * onto a line of its own after a list or quote. Falls back to a trailing paragraph after a code block.
 */
export function appendInline(html: string, inner: string): string {
  const m = /<\/(?:p|li)>(?:\s*<\/(?:ul|ol|li|blockquote)>)*\s*$/.exec(html);
  if (m) return html.slice(0, m.index) + inner + html.slice(m.index);
  return `${html}<p>${inner}</p>`;
}

/** Plain-text version for previews and notifications. */
export function plainText(src: string): string {
  return src
    .replace(/\[([^\]]+)\]\(mention:[^)]*\)/g, '$1')
    .replace(/```[\s\S]*?```/g, ' [code] ')
    .replace(/\\([!-/:-@[-`{-~])/g, '$1') // the composer escapes literal markup
    .replace(/[*_~`>]/g, '')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/\s+/g, ' ')
    .trim();
}

/** Text to put on the clipboard when a message is copied: the Markdown as written, with mentions shown as their
 *  names and the composer's escapes removed. Line breaks and code are kept, unlike `plainText`. */
export function copyText(src: string): string {
  // code is left exactly as written: a backslash there is the author's, not an escape
  return src.split(/(?<!\\)(```[\s\S]*?```|`[^`\n]*`)/).map((part, i) => i % 2 ? part : part
    .replace(/\[([^\]]+)\]\(mention:[^)]*\)/g, '$1')
    .replace(/\\([!-/:-@[-`{-~])/g, '$1')).join('');
}

/** Replace "@Name" typed by the user with mention links, for the names that were picked from the completion list. */
export function encodeMentions(text: string, picks: Array<{ name: string; kind: 'user' | 'channel' | 'here'; id?: string }>): string {
  let out = text;
  for (const p of [...picks].sort((a, b) => b.name.length - a.name.length)) {
    const target = p.kind === 'user' ? `mention:user:${p.id}` : `mention:${p.kind}`;
    const re = new RegExp(`(^|[\\s(])@${p.name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}(?=$|[\\s.,;:!?)])`, 'g');
    out = out.replace(re, (_m, pre: string) => `${pre}[@${p.name}](${target})`);
  }
  return out;
}
