import type { ConvEntry, SidebarSection } from '@app/client-sdk';
import { useState } from 'react';
import { useToast } from '../../components/Toast';
import { Button, ConfirmDialog, Dialog, Field, type MenuItem } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';

/** Name a new section, or rename one (PRD 3.2, M14-07). */
export function SectionNameDialog({ initial = '', title, onSubmit, onClose }: { initial?: string; title: string; onSubmit: (name: string) => Promise<void>; onClose: () => void }) {
  const tt = useT();
  const [name, setName] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const ok = name.trim().length > 0;
  const submit = async () => {
    if (!ok || busy) return;
    setBusy(true); setErr(null);
    try { await onSubmit(name.trim()); onClose(); } catch (e) { setErr(errorText(tt, e)); setBusy(false); }
  };
  return (
    <Dialog title={title} onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!ok} onClick={() => void submit()}>{tt('common.save')}</Button>
    </>}>
      <Field label={tt('section.name')} hint={tt('section.nameHint')}>{(id) => (
        <input id={id} value={name} maxLength={40} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) void submit(); }} />
      )}</Field>
      {err && <div className="auth-error" role="alert">{err}</div>}
    </Dialog>
  );
}

type Pending = { kind: 'create'; move?: string } | { kind: 'rename'; section: SidebarSection } | { kind: 'delete'; section: SidebarSection } | null;

/** Everything the sidebar does with sections: menus, the dialogs they open, and the calls behind them. */
export function useSections(sections: SidebarSection[]) {
  const tt = useT();
  const { api, client } = useApp();
  const toast = useToast();
  const [pending, setPending] = useState<Pending>(null);
  const fail = (e: unknown) => toast.push(errorText(tt, e), { kind: 'error' });

  const move = (convId: string, sectionId: string | null) => { client.moveToSection(convId, sectionId).catch(fail); };
  const create = async (name: string, moveConv?: string) => {
    const r = await api.me.createSection(name);
    client.store.setSections([...client.store.getState().sections.filter((s) => s.id !== r.section.id), r.section]);
    if (moveConv) await client.moveToSection(moveConv, r.section.id);
  };
  const reorder = (id: string, dir: -1 | 1) => {
    const ids = sections.map((s) => s.id);
    const i = ids.indexOf(id);
    const j = i + dir;
    if (i < 0 || j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    api.me.orderSections(ids).then((r) => client.store.setSections(r.items), fail);
  };

  /** The "⋯" menu of a section header. */
  const headerItems = (s: SidebarSection, i: number): MenuItem[] => [
    { label: tt('section.rename'), onSelect: () => setPending({ kind: 'rename', section: s }) },
    { label: tt('section.moveUp'), hidden: i === 0, onSelect: () => reorder(s.id, -1) },
    { label: tt('section.moveDown'), hidden: i === sections.length - 1, onSelect: () => reorder(s.id, 1) },
    { label: tt('section.delete'), danger: true, sep: true, onSelect: () => setPending({ kind: 'delete', section: s }) },
  ];

  /** The right-click menu of a conversation row. */
  const rowItems = (e: ConvEntry): MenuItem[] => {
    const cur = e.membership?.section_id ?? null;
    const id = e.conversation.id;
    return [
      { label: tt('section.moveTo'), children: [
        ...sections.map((s) => ({ label: s.name, checked: cur === s.id, onSelect: () => move(id, s.id) })),
        { label: tt('section.new'), sep: sections.length > 0, onSelect: () => setPending({ kind: 'create', move: id }) },
      ] },
      { label: tt('section.removeFrom'), hidden: !cur || !sections.some((s) => s.id === cur), onSelect: () => move(id, null) },
    ];
  };

  const dialogs = pending?.kind === 'create' ? (
    <SectionNameDialog title={tt('section.create')} onClose={() => setPending(null)} onSubmit={(n) => create(n, pending.move)} />
  ) : pending?.kind === 'rename' ? (
    <SectionNameDialog title={tt('section.rename')} initial={pending.section.name} onClose={() => setPending(null)}
      onSubmit={async (n) => { const r = await api.me.renameSection(pending.section.id, n); client.store.setSections(client.store.getState().sections.map((s) => (s.id === r.section.id ? r.section : s))); }} />
  ) : pending?.kind === 'delete' ? (
    <ConfirmDialog title={tt('section.deleteTitle', { name: pending.section.name })} body={tt('section.deleteBody')} confirmLabel={tt('section.delete')} danger
      onClose={() => setPending(null)}
      onConfirm={async () => { await api.me.deleteSection(pending.section.id); client.store.setSections(client.store.getState().sections.filter((s) => s.id !== pending.section.id)); }} />
  ) : null;

  return { headerItems, rowItems, startCreate: () => setPending({ kind: 'create' }), move, dialogs };
}
