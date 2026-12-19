import { describe, expect, it } from 'vitest';
import { renderMarkdown } from '../src/lib/markdown';

// Message bodies come from other users: rendering must never produce markup that runs script or loads content.
const PAYLOADS = [
  '<script>alert(1)</script>',
  '<img src=x onerror=alert(1)>',
  '<svg onload=alert(1)>',
  '<iframe src="https://example.com"></iframe>',
  '<a href="javascript:alert(1)">x</a>',
  '[x](javascript:alert(1))',
  '[x](JaVaScRiPt:alert(1))',
  '[x]( javascript:alert(1))',
  '[x](java&#115;cript:alert(1))',
  '[x](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)',
  '[x](vbscript:msgbox(1))',
  '[x](file:///etc/passwd)',
  '![img](https://example.com/a.png)',
  '<div style="background:url(javascript:alert(1))">x</div>',
  '[x](https://example.com "a\\" onmouseover=\\"alert(1)")',
  '`<script>alert(1)</script>`',
  '```html\n<script>alert(1)</script>\n```',
  '```"><img src=x onerror=alert(1)>\ncode\n```',
  '[@x](mention:user:"><img src=x onerror=alert(1)>)',
  '**<b onclick=alert(1)>bold</b>**',
  '> <img src=x onerror=alert(1)>',
  'javascript:alert(1)',
  'https://example.com/<script>',
];

function check(html: string) {
  const doc = new DOMParser().parseFromString(`<body>${html}</body>`, 'text/html');
  expect(doc.querySelectorAll('script,iframe,img,svg,object,embed,style,form,input').length).toBe(0);
  for (const el of doc.body.querySelectorAll('*')) {
    for (const a of el.attributes) {
      expect(a.name.startsWith('on'), `${a.name} on <${el.tagName}>`).toBe(false);
      expect(a.name).not.toBe('style');
      if (a.name === 'href' || a.name === 'src') expect(a.value === '#' || /^(https?:|mailto:)/i.test(a.value), `${a.name}=${a.value}`).toBe(true);
    }
    if (el.tagName === 'A' && el.getAttribute('href') !== '#') {
      expect(el.getAttribute('rel')).toContain('noopener');
      expect(el.getAttribute('target')).toBe('_blank');
    }
  }
}

describe('markdown rendering is safe against XSS', () => {
  for (const p of PAYLOADS) it(JSON.stringify(p), () => check(renderMarkdown(p, { selfId: 'me', copyLabel: 'Copy' })));

  it('keeps the supported subset', () => {
    const html = renderMarkdown('**b** *i* ~~s~~ `c`\n\n> q\n\n- a\n- b\n\n1. x\n\n[l](https://example.com)\n\n```go\nfunc f() {}\n```');
    for (const tag of ['<strong>', '<em>', '<s>', '<code>', '<blockquote>', '<ul>', '<ol>', 'href="https://example.com"', 'class="code-block"', 'hljs']) expect(html).toContain(tag);
  });

  it('a copy label cannot inject markup', () => {
    check(renderMarkdown('```\nx\n```', { copyLabel: '"><img src=x onerror=alert(1)>' }));
  });
});

describe('code block copy button', () => {
  it('carries the translated label, and no button at all without one (copied HTML)', () => {
    expect(renderMarkdown('```\nx\n```', { copyLabel: '复制' })).toContain('>复制</button>');
    const bare = renderMarkdown('```\nx\n```');
    expect(bare).not.toContain('<button');
    expect(bare).not.toContain('Copy');
  });
});
