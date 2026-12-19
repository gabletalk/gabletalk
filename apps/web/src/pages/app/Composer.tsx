import type { CommandInfo, FileRef, User } from '@app/client-sdk';
import { toggleMark } from 'prosemirror-commands';
import { type Command, EditorState, Selection } from 'prosemirror-state';
import { EditorView } from 'prosemirror-view';
import 'prosemirror-view/style/prosemirror.css';
import { type DragEvent, type FormEvent, useCallback, useEffect, useRef, useState } from 'react';
import { Icon } from '../../components/Icon';
import type { IconName } from '../../components/icons.generated';
import { useToast } from '../../components/Toast';
import { Avatar, Button } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useCustomEmoji } from '../../lib/app';
import { Emoji } from '../../components/Emoji';
import { blockActive, editorPlugins, linkRange, markActive, setLink, toggleCodeBlock, toggleList, toggleQuote } from '../../lib/editor/commands';
import { fromMarkdown, isEmptyDoc, toMarkdown } from '../../lib/editor/markdown';
import { isSafeHref, schema } from '../../lib/editor/schema';
import { customEmojiName, searchEmoji } from '../../lib/emoji';
import { setEmojiSources } from '../../lib/editor/emoji';
import { isMac, modKey } from '../../lib/shortcuts';
import { bytes } from '../../lib/time';
import { useUserSearch } from './Dialogs';
import { EmojiPicker } from './MessageList';
import { drafts } from '../../lib/drafts';
import { commandQuery, loadCommands, parseCommand, resultNotices } from '../../lib/commands';

interface Upload { key: string; name: string; status: 'uploading' | 'done' | 'failed'; file?: FileRef; error?: string; abort?: AbortController; blob: File }
type Pick = { name: string; kind: 'user' | 'channel' | 'here'; id?: string };
type Suggest = { kind: 'mention' | 'emoji' | 'command'; query: string; start: number };
/** An open completion, with the document range of the typed "@que" / ":que" it replaces. */
type LiveSuggest = Suggest & { from: number; to: number };

export function detectSuggest(text: string, caret: number): Suggest | null {
  const before = text.slice(0, caret);
  // "@" opens mentions unless it follows a character an email address can contain (a@b.com), so it works
  // after Chinese text and punctuation too ("好了，@Ann"), where no space is typed
  const m = /(^|[^A-Za-z0-9._%+\-@])@([^\s@]{0,30})$/.exec(before);
  if (m) return { kind: 'mention', query: m[2], start: caret - m[2].length - 1 };
  const e = /(^|\s):([a-z0-9_+-]{2,})$/i.exec(before);
  if (e) return { kind: 'emoji', query: e[2], start: caret - e[2].length - 1 };
  return null;
}

/** The completion the caret is in, if any. Mentions count as one placeholder character. */
function findSuggest(state: EditorState, commands: boolean): LiveSuggest | null {
  const { $from, empty } = state.selection;
  if (!empty || $from.parent.type.spec.code || markActive(state, schema.marks.code)) return null;
  const before = $from.parent.textBetween(0, $from.parentOffset, undefined, '￼');
  // "/name" opens the command list, only at the very start of the message
  const cq = commands && $from.parent === state.doc.firstChild && $from.parent.type === schema.nodes.paragraph ? commandQuery(before) : null;
  if (cq !== null) return { kind: 'command', query: cq, start: 0, from: $from.start(), to: $from.pos };
  const s = detectSuggest(before, before.length);
  return s && { ...s, from: $from.start() + s.start, to: $from.pos };
}

export interface ComposerProps {
  draftKey: string;
  placeholder: string;
  onSend(text: string, files: FileRef[], o: { alsoToChannel: boolean }): void;
  onTyping?(): void;
  onEditLast?(): void;
  allowMentionAll?: boolean;
  alsoToChannelOption?: boolean;
  autoFocus?: boolean;
  /** Edit an existing message: starts from its text, saves through onSend, keeps no draft and takes no files. */
  edit?: { initial: string; busy?: boolean; onCancel(): void };
  /** Where slash commands run. Without it "/..." is sent as text. */
  commands?: { conversationId: string; threadRootId?: string };
}

const readDraft = (key: string) => drafts.read(key);
const writeDraft = (key: string, md: string) => drafts.write(key, md);
const startText = (p: ComposerProps) => (p.edit ? p.edit.initial : readDraft(p.draftKey));

export function Composer(p: ComposerProps) {
  const tt = useT();
  const { api, prefs, workspace, isAdmin, isGuest } = useApp();
  const toast = useToast();
  const mountRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const [md, setMd] = useState(() => startText(p));
  const [empty, setEmpty] = useState(() => isEmptyDoc(fromMarkdown(md)));
  const [, setTick] = useState(0); // re-render the toolbar's active states on selection changes
  const [uploads, setUploads] = useState<Upload[]>([]);
  const [suggest, setSuggest] = useState<LiveSuggest | null>(null);
  const [sel, setSel] = useState(0);
  const [emoji, setEmoji] = useState(false);
  const emojiRef = useRef<HTMLButtonElement>(null);
  const closeEmoji = useCallback(() => setEmoji(false), []);
  const [linkEdit, setLinkEdit] = useState<string | null>(null);
  const [drag, setDrag] = useState(false);
  const [also, setAlso] = useState(false);
  const [toolbar, setToolbar] = useState(() => localStorage.getItem('composer.toolbar') !== 'off');
  const sendOnEnter = prefs.ui?.send_on_enter !== false;
  const maxBytes = workspace.policies.max_upload_bytes;

  const users = useUserSearch(suggest?.kind === 'mention' ? suggest.query : '\u0000');
  const mentionItems: Array<{ label: string; pick: Pick; sub?: string }> = suggest?.kind === 'mention' ? [
    ...(p.allowMentionAll && !isGuest && (workspace.policies.mention_all_scope === 'everyone' || isAdmin) ? [
      { label: 'channel', pick: { name: 'channel', kind: 'channel' as const }, sub: tt('comp.notifyAll') },
      { label: 'here', pick: { name: 'here', kind: 'here' as const }, sub: tt('comp.notifyOnline') },
    ].filter((x) => x.label.startsWith(suggest.query.toLowerCase())) : []),
    ...users.filter((u) => u.display_name.toLowerCase().includes(suggest.query.toLowerCase())).slice(0, 6).map((u: User) => ({ label: u.display_name, sub: u.role === 'guest' ? [tt('user.guest'), u.title].filter(Boolean).join(' · ') : u.title ?? undefined, pick: { name: u.display_name, kind: 'user' as const, id: u.id } })),
  ] : [];
  const customEmoji = useCustomEmoji();
  setEmojiSources(customEmoji); // the editor shows these as images
  const emojiItems = suggest?.kind === 'emoji' ? searchEmoji(suggest.query, 8, customEmoji) : [];
  const [cmds, setCmds] = useState<CommandInfo[]>([]);
  const [running, setRunning] = useState(false);
  useEffect(() => {
    if (suggest?.kind === 'command' && !cmds.length) loadCommands(api).then(setCmds, () => {});
  }, [suggest?.kind, cmds.length, api]);
  const commandItems = suggest?.kind === 'command' ? cmds.filter((c) => c.name.startsWith(suggest.query)).slice(0, 8) : [];
  const count = suggest?.kind === 'mention' ? mentionItems.length : suggest?.kind === 'command' ? commandItems.length : emojiItems.length;

  const startUpload = useCallback((blob: File) => {
    if (blob.size > maxBytes) { toast.push(tt('err.FILE_TOO_LARGE') + ` (${bytes(maxBytes)})`, { kind: 'error' }); return; }
    const key = `${Date.now()}-${Math.random()}`;
    const ctl = new AbortController();
    setUploads((u) => [...u, { key, name: blob.name, status: 'uploading', abort: ctl, blob }]);
    api.files.upload(blob, 'attachment', ctl.signal).then(
      (f) => setUploads((u) => u.map((x) => (x.key === key ? { ...x, status: 'done', file: { id: f.id, name: f.name, mime: f.mime, size_bytes: f.size_bytes } } : x))),
      (e) => { if ((e as Error).name !== 'AbortError') setUploads((u) => u.map((x) => (x.key === key ? { ...x, status: 'failed', error: errorText(tt, e) } : x))); },
    );
  }, [api, maxBytes, toast, tt]);
  const retryUpload = (u: Upload) => { setUploads((x) => x.filter((y) => y.key !== u.key)); startUpload(u.blob); };

  const ready = uploads.every((u) => u.status !== 'uploading');
  const canSend = ready && !running && (!empty || uploads.some((u) => u.status === 'done'));

  const run = (cmd: Command) => { const v = viewRef.current; if (!v) return; cmd(v.state, v.dispatch, v); v.focus(); };
  const send = () => {
    const v = viewRef.current;
    if (!v || !canSend || p.edit?.busy) return;
    const files = uploads.filter((u) => u.status === 'done').map((u) => u.file!);
    const text = isEmptyDoc(v.state.doc) ? '' : toMarkdown(v.state.doc).trim();
    const cmd = p.commands && !p.edit && !files.length ? parseCommand(v.state.doc.firstChild?.textContent ?? '', text) : null;
    if (cmd) { void runCommand(cmd, text); return; }
    p.onSend(text, files, { alsoToChannel: also });
    if (p.edit) return; // the message view closes the editor once the edit is saved
    clear();
  };
  // A known command runs; anything else that starts with "/" (a path, say) is sent as text.
  const runCommand = async (cmd: { name: string; text: string }, text: string) => {
    const where = p.commands!;
    const key = p.draftKey;
    // The user may switch conversations while this awaits: then clear only the draft the
    // command was typed in, never the editor (it now holds another conversation's draft).
    const done = () => { if (firstKey.current === key) clear(); else drafts.write(key, '', true); };
    setRunning(true);
    try {
      const list = await loadCommands(api).catch(() => [] as CommandInfo[]);
      if (!list.some((c) => c.name === cmd.name)) { p.onSend(text, [], { alsoToChannel: also }); done(); return; }
      const r = await api.conversations.runCommand(where.conversationId, { command: cmd.name, text: cmd.text, thread_root_id: where.threadRootId });
      done();
      for (const n of resultNotices(tt, cmd.name, r)) toast.push(n, { long: !r.builtin });
    } catch (e) {
      toast.push(errorText(tt, e), { kind: 'error' }); // the command stays in the composer to try again
    } finally {
      setRunning(false);
    }
  };
  const clear = () => {
    const v = viewRef.current; if (!v) return;
    v.updateState(EditorState.create({ doc: fromMarkdown(''), plugins: v.state.plugins }));
    setMd(''); setEmpty(true); setUploads([]); setSuggest(null); setAlso(false);
    unsaved.current = null;
    drafts.write(p.draftKey, '', true); // and on my other devices, at once
  };
  const applySuggest = (i: number) => {
    const v = viewRef.current;
    if (!v || !suggest) return;
    const { from, to } = suggest;
    if (suggest.kind === 'command') {
      const it = commandItems[i]; if (!it) return;
      v.dispatch(v.state.tr.insertText(`/${it.name} `, from, to).scrollIntoView());
    } else if (suggest.kind === 'mention') {
      const it = mentionItems[i]; if (!it) return;
      const node = schema.nodes.mention.create({ kind: it.pick.kind, id: it.pick.id ?? '', name: it.pick.name });
      v.dispatch(v.state.tr.replaceWith(from, to, [node, schema.text(' ')]).scrollIntoView());
    } else {
      const it = emojiItems[i]; if (!it) return;
      const custom = customEmojiName(it[1]);
      if (custom) v.dispatch(v.state.tr.replaceWith(from, to, [schema.nodes.emoji.create({ name: custom }), schema.text(' ')]).scrollIntoView());
      else v.dispatch(v.state.tr.insertText(`${it[1]} `, from, to).scrollIntoView());
    }
    setSuggest(null);
    v.focus();
  };
  const insertText = (s: string) => {
    const v = viewRef.current; if (!v) return;
    const custom = customEmojiName(s);
    v.dispatch((custom ? v.state.tr.replaceSelectionWith(schema.nodes.emoji.create({ name: custom }), true) : v.state.tr.insertText(s)).scrollIntoView());
    v.focus();
  };

  // The editor's handlers outlive renders: they read the latest values through this ref.
  const live = useRef({ send, applySuggest, suggest, count, sel, sendOnEnter, p, startUpload });
  live.current = { send, applySuggest, suggest, count, sel, sendOnEnter, p, startUpload };

  const makeState = (markdown: string) => EditorState.create({
    doc: fromMarkdown(markdown),
    // editing a message starts at its end
    selection: p.edit ? Selection.atEnd(fromMarkdown(markdown)) : undefined,
    plugins: editorPlugins({
      sendOnEnter: () => live.current.sendOnEnter,
      send: () => { live.current.send(); return true; },
      editLast: () => { if (!live.current.p.onEditLast) return false; live.current.p.onEditLast(); return true; },
    }),
  });

  useEffect(() => {
    const view = new EditorView(mountRef.current!, {
      state: makeState(startText(p)),
      attributes: (s) => ({
        class: `md pm${isEmptyDoc(s.doc) && s.doc.childCount === 1 && s.doc.firstChild!.type === schema.nodes.paragraph ? ' is-empty' : ''}`,
        role: 'textbox', 'aria-multiline': 'true',
        'aria-label': live.current.p.placeholder, 'data-placeholder': live.current.p.placeholder,
      }),
      dispatchTransaction(tr) {
        const next = view.state.apply(tr);
        view.updateState(next);
        if (tr.docChanged) {
          const e = isEmptyDoc(next.doc);
          setEmpty(e);
          setMd(e ? '' : toMarkdown(next.doc));
          if (!e) live.current.p.onTyping?.();
        }
        const s = view.composing ? null : findSuggest(next, !!live.current.p.commands && !live.current.p.edit);
        setSuggest(s);
        if (tr.docChanged || tr.selectionSet) setTick((x) => x + 1);
      },
      handleKeyDown(_v, e) {
        const l = live.current;
        if (e.isComposing) return false;
        if (e.key === 'Escape' && l.p.edit && !(l.suggest && l.count > 0)) { l.p.edit.onCancel(); return true; }
        if (!l.suggest || l.count === 0) return false;
        if (e.key === 'ArrowDown') { setSel((s) => (s + 1) % l.count); return true; }
        if (e.key === 'ArrowUp') { setSel((s) => (s - 1 + l.count) % l.count); return true; }
        if (e.key === 'Enter' || e.key === 'Tab') { l.applySuggest(l.sel); return true; }
        if (e.key === 'Escape') { setSuggest(null); return true; }
        return false;
      },
      handlePaste(v, e) {
        const files = [...(e.clipboardData?.files ?? [])];
        if (files.length) { if (!live.current.p.edit) files.forEach(live.current.startUpload); return true; }
        // A pasted URL over selected text links that text.
        const url = e.clipboardData?.getData('text/plain').trim() ?? '';
        if (!v.state.selection.empty && /^https?:\/\/\S+$/i.test(url)) return setLink(url)(v.state, v.dispatch);
        return false;
      },
      // Files dropped on the editor are uploaded by the composer's own drop handler.
      handleDrop: (_v, e) => !!(e as globalThis.DragEvent).dataTransfer?.files.length,
    });
    viewRef.current = view;
    return () => { view.destroy(); viewRef.current = null; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Drafts are saved 250 ms after typing stops; whatever is still waiting is written at once when the
  // conversation changes, the composer goes away, or the page is closed or reloaded.
  const unsaved = useRef<{ key: string; md: string } | null>(null);
  const flushDraft = useCallback(() => {
    const d = unsaved.current;
    unsaved.current = null;
    if (d) writeDraft(d.key, d.md);
  }, []);
  useEffect(() => {
    window.addEventListener('pagehide', flushDraft);
    return () => { window.removeEventListener('pagehide', flushDraft); flushDraft(); };
  }, [flushDraft]);

  // reload the draft when switching conversation
  const firstKey = useRef(p.draftKey);
  useEffect(() => {
    const v = viewRef.current;
    if (v && firstKey.current !== p.draftKey) {
      flushDraft();
      firstKey.current = p.draftKey;
      const d = startText(p);
      v.updateState(makeState(d));
      setMd(d); setEmpty(isEmptyDoc(v.state.doc));
    }
    setUploads([]); setSuggest(null); setLinkEdit(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [p.draftKey]);
  useEffect(() => {
    // md belongs to the previous conversation until the reload above has re-rendered
    if (p.edit || firstKey.current !== p.draftKey || md === readDraft(p.draftKey)) { unsaved.current = null; return undefined; }
    unsaved.current = { key: p.draftKey, md };
    const h = setTimeout(flushDraft, 250);
    return () => clearTimeout(h);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [md, p.draftKey]);
  // the same draft changed on another device: take it unless there is typing here not saved yet
  useEffect(() => drafts.onRemote((key, text) => {
    const v = viewRef.current;
    if (!v || p.edit || key !== firstKey.current || unsaved.current) return;
    v.updateState(makeState(text));
    setMd(text); setEmpty(isEmptyDoc(v.state.doc));
  }), [p.edit]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (p.autoFocus) viewRef.current?.focus(); }, [p.draftKey, p.autoFocus]);
  // an edited message opens in place: bring the whole editor into view
  useEffect(() => { if (p.edit) mountRef.current?.closest('.comp')?.scrollIntoView({ block: 'nearest' }); }, [p.edit === undefined]); // eslint-disable-line react-hooks/exhaustive-deps
  // placeholder text lives in the editor's attributes
  useEffect(() => { const v = viewRef.current; if (v) v.updateState(v.state); }, [p.placeholder]);
  useEffect(() => setSel(0), [suggest?.kind, suggest?.query]);

  const st = viewRef.current?.state;
  const M = schema.marks; const N = schema.nodes;
  const formats: Fmt[][] = [
    [
      { id: 'bold', icon: 'bold', key: 'B', cmd: toggleMark(M.strong), on: (s) => markActive(s, M.strong) },
      { id: 'italic', icon: 'italic', key: 'I', cmd: toggleMark(M.em), on: (s) => markActive(s, M.em) },
      { id: 'strike', icon: 'strikethrough', key: 'X', shift: true, cmd: toggleMark(M.strike), on: (s) => markActive(s, M.strike) },
    ],
    [
      { id: 'link', icon: 'link', cmd: () => { setLinkEdit(st ? linkRange(st)?.href ?? '' : ''); return true; }, on: (s) => markActive(s, M.link) },
      { id: 'olist', icon: 'list-ordered', key: '7', shift: true, cmd: toggleList(N.ordered_list), on: (s) => blockActive(s, N.ordered_list) },
      { id: 'list', icon: 'list-unordered', key: '8', shift: true, cmd: toggleList(N.bullet_list), on: (s) => blockActive(s, N.bullet_list) },
    ],
    [
      { id: 'quote', icon: 'double-quotes-l', key: '9', shift: true, cmd: toggleQuote, on: (s) => blockActive(s, N.blockquote) },
      { id: 'code', icon: 'code-s-slash', cmd: toggleMark(M.code), on: (s) => markActive(s, M.code) },
      { id: 'codeBlock', icon: 'code-block', cmd: toggleCodeBlock, on: (s) => blockActive(s, N.code_block) },
    ],
  ];
  const saveLink = (e: FormEvent) => {
    e.preventDefault();
    const raw = (linkEdit ?? '').trim();
    const href = raw && !/^[a-z][a-z0-9+.-]*:/i.test(raw) ? `https://${raw}` : raw;
    if (href && !isSafeHref(href)) return;
    setLinkEdit(null);
    run(setLink(href));
  };
  const onDrop = (e: DragEvent) => { e.preventDefault(); setDrag(false); if (!p.edit) [...e.dataTransfer.files].forEach(startUpload); };

  return (
    <div className={`comp${p.edit ? ' editing' : ''}`} onDragOver={(e) => { if (!p.edit && e.dataTransfer.types.includes('Files')) { e.preventDefault(); setDrag(true); } }} onDragLeave={() => setDrag(false)} onDrop={onDrop}>
      {drag && <div className="dropzone">{tt('comp.drop')}</div>}
      {suggest && count > 0 && (
        <div className="suggest" role="listbox" aria-label={tt('comp.suggestions')}>
          {suggest.kind === 'command' ? commandItems.map((c, i) => (
            <button key={c.name} role="option" aria-selected={i === sel} className={`cmd${i === sel ? ' on' : ''}`} onMouseDown={(e) => { e.preventDefault(); applySuggest(i); }}>
              <span className="name">/{c.name}{c.usage_hint && <span className="usage"> {c.usage_hint}</span>}</span>
              <span className="sub">{c.builtin ? tt(`cmd.desc.${c.name}`) : c.description}</span>
            </button>
          )) : suggest.kind === 'mention' ? mentionItems.map((it, i) => (
            <button key={it.label} role="option" aria-selected={i === sel} className={i === sel ? 'on' : ''} onMouseDown={(e) => { e.preventDefault(); applySuggest(i); }}>
              {it.pick.kind === 'user' ? <Avatar id={it.pick.id!} name={it.label} size={22} /> : <Icon name="at" size={16} />}<span>{it.label}</span>{it.sub && <span className="sub">{it.sub}</span>}
            </button>
          )) : emojiItems.map(([n, e], i) => (
            <button key={n} role="option" aria-selected={i === sel} className={i === sel ? 'on' : ''} onMouseDown={(ev) => { ev.preventDefault(); applySuggest(i); }}><Emoji e={e} /><span>:{n}:</span></button>
          ))}
        </div>
      )}
      {toolbar && (
        <div className="tb" role="toolbar" aria-label={tt('comp.format')}>
          {formats.map((group, i) => [
            i > 0 && <span key={`sep${i}`} className="sep" aria-hidden />,
            ...group.map((f) => {
              const keys = f.key ? comboText(f) : '';
              const on = !!st && f.on(st);
              return (
                // mousedown keeps the editor's selection; the click runs the command
                <button key={f.id} className={`icon-btn${on ? ' on' : ''}`} aria-label={tt(`comp.${f.id}`)} aria-pressed={on} aria-keyshortcuts={f.key ? comboAria(f) : undefined}
                  data-tip={keys ? `${tt(`comp.${f.id}`)} ${keys}` : tt(`comp.${f.id}`)} onMouseDown={(e) => e.preventDefault()} onClick={() => run(f.cmd)}>
                  <Icon name={f.icon} size={15} />
                </button>
              );
            }),
          ])}
        </div>
      )}
      {linkEdit !== null && (
        <form className="link-pop" onSubmit={saveLink} onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); setLinkEdit(null); viewRef.current?.focus(); } }}>
          <Icon name="link" size={15} />
          <input autoFocus type="text" inputMode="url" value={linkEdit} placeholder="https://" aria-label={tt('comp.linkUrl')} onChange={(e) => setLinkEdit(e.target.value)} />
          {st && linkRange(st) && <button type="button" className="link-btn" onClick={() => { setLinkEdit(null); run(setLink('')); }}>{tt('comp.linkRemove')}</button>}
          <button type="button" className="link-btn" onClick={() => { setLinkEdit(null); viewRef.current?.focus(); }}>{tt('common.cancel')}</button>
          <button type="submit" className="link-btn" disabled={!linkEdit.trim()}>{tt('common.save')}</button>
        </form>
      )}
      {uploads.length > 0 && (
        <div className="upload-list" aria-label={tt('comp.attachments')}>
          {uploads.map((u) => (
            <span key={u.key} className={`chip ${u.status === 'failed' ? 'failed' : ''}`}>
              {u.name} · {u.status === 'uploading' ? tt('comp.uploading') : u.status === 'failed' ? <>{u.error} <button className="link-btn" onClick={() => retryUpload(u)}>{tt('common.retry')}</button></> : bytes(u.file!.size_bytes)}
              <button className="icon-btn" aria-label={tt('comp.removeFile', { name: u.name })} onClick={() => { u.abort?.abort(); setUploads((x) => x.filter((y) => y.key !== u.key)); }}><Icon name="close" size={12} /></button>
            </span>
          ))}
        </div>
      )}
      <div ref={mountRef} className="pm-host" />
      {p.alsoToChannelOption && <label className="also"><input type="checkbox" checked={also} onChange={(e) => setAlso(e.target.checked)} />{tt('comp.alsoToChannel')}</label>}
      <div className="bt">
        {!p.edit && <button className="icon-btn" aria-label={tt('comp.attach')} data-tip={tt('comp.attach')} onClick={() => fileRef.current?.click()}><Icon name="attachment-2" size={16} /></button>}
        <input ref={fileRef} type="file" multiple hidden onChange={(e) => { [...(e.target.files ?? [])].forEach(startUpload); e.target.value = ''; }} />
        <button ref={emojiRef} className="icon-btn" aria-label={tt('emoji.pick')} data-tip={tt('emoji.pick')} aria-expanded={emoji} onClick={() => setEmoji((v) => !v)}><Icon name="emotion-happy" size={16} /></button>
        {emoji && <EmojiPicker anchor={emojiRef} onPick={insertText} onClose={closeEmoji} />}
        <button className="icon-btn" aria-label={tt('comp.mention')} data-tip={tt('comp.mention')} onMouseDown={(e) => e.preventDefault()} onClick={() => {
          const v = viewRef.current; if (!v) return;
          const { $from } = v.state.selection;
          const prev = $from.parent.textBetween(0, $from.parentOffset, undefined, '￼').slice(-1);
          insertText(prev && !/\s/.test(prev) ? ' @' : '@');
        }}><Icon name="at" size={16} /></button>
        <span className="sep" aria-hidden />
        <button className="icon-btn" aria-label={toolbar ? tt('comp.hideToolbar') : tt('comp.showToolbar')} aria-pressed={toolbar} data-tip={toolbar ? tt('comp.hideToolbar') : tt('comp.showToolbar')} onClick={() => { setToolbar(!toolbar); localStorage.setItem('composer.toolbar', toolbar ? 'off' : 'on'); }}>{toolbar ? <Icon name="arrow-down-s" size={16} /> : <Icon name="arrow-up-s" size={16} />}</button>
        <span className="grow" />
        {p.edit ? (
          <>
            <span className="hint">{sendOnEnter ? tt('comp.hintEditEnter') : tt('comp.hintEditModEnter', { mod: modKey() })}</span>
            <Button onClick={p.edit.onCancel}>{tt('common.cancel')}</Button>
            <Button variant="primary" busy={p.edit.busy} disabled={!canSend} onClick={send}>{tt('common.save')}</Button>
          </>
        ) : (
          <>
            <span className="hint">{sendOnEnter ? tt('comp.hintEnter') : tt('comp.hintModEnter', { mod: modKey() })}</span>
            <button className="send" disabled={!canSend} onClick={send}><Icon name="send-plane-2" size={15} fill /><span>{tt('comp.send')}</span></button>
          </>
        )}
      </div>
    </div>
  );
}

type FmtKey = { key?: string; shift?: boolean };
interface Fmt extends FmtKey { id: string; icon: IconName; cmd: Command; on: (s: EditorState) => boolean }

const comboText = (f: FmtKey) => (isMac() ? `${modKey()}${f.shift ? '⇧' : ''}${f.key}` : `Ctrl+${f.shift ? 'Shift+' : ''}${f.key}`);
const comboAria = (f: FmtKey) => `${isMac() ? 'Meta' : 'Control'}+${f.shift ? 'Shift+' : ''}${f.key}`;

export { Button };
