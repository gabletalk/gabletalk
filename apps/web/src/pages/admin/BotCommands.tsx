import type { Bot, SlashCommand } from '@app/client-sdk';
import { useCallback, useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { Button, ConfirmDialog, Dialog, ErrorBox, Field, Menu, Skeleton } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { SecretDialog, useRun } from './kit';

/** Custom slash commands that run as one bot. */
export function BotCommandsDialog({ bot, onClose }: { bot: Bot; onClose: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [items, setItems] = useState<SlashCommand[] | null>(null);
  const [reserved, setReserved] = useState<string[]>([]);
  const [error, setError] = useState<unknown>(null);
  const [form, setForm] = useState<SlashCommand | 'new' | null>(null);
  const [secret, setSecret] = useState<string | null>(null);
  const [remove, setRemove] = useState<SlashCommand | null>(null);
  const load = useCallback(async () => {
    setError(null);
    try {
      const r = await api.admin.slashCommands();
      setItems(r.items.filter((c) => c.bot_id === bot.user.id));
      setReserved(r.builtin);
    } catch (e) { setError(e); }
  }, [api, bot.user.id]);
  useEffect(() => { void load(); }, [load]);
  const active = bot.user.status === 'active';

  if (secret) return <SecretDialog title={tt('cmds.secret')} hint={tt('cmds.secretHint')} url={secret} onClose={() => setSecret(null)} />;
  if (form) return <CommandForm botId={bot.user.id} cmd={form === 'new' ? null : form} reserved={reserved} onClose={() => setForm(null)} onSaved={(s) => { setForm(null); if (s) setSecret(s); void load(); }} />;

  return (
    <Dialog title={tt('cmds.title', { name: bot.user.display_name })} wide onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.close')}</Button>
      {active && <Button variant="primary" onClick={() => setForm('new')}><Icon name="add" size={14} />{tt('cmds.new')}</Button>}</>}>
      <p className="note">{tt('cmds.intro')}</p>
      {error ? <ErrorBox text={errorText(tt, error)} onRetry={() => void load()} /> : items === null ? <Skeleton rows={2} h={22} /> : items.length === 0 ? <p className="sub">{tt('cmds.none')}</p> : (
        <div className="tbl-wrap"><table className="tbl">
          <thead><tr><th>{tt('cmds.name')}</th><th>{tt('cmds.description')}</th><th>{tt('events.url')}</th><th>{tt('admin.status')}</th><th /></tr></thead>
          <tbody>{items.map((c) => (
            <tr key={c.id}>
              <td><code>/{c.name}</code>{c.usage_hint && <span className="sub"> {c.usage_hint}</span>}</td>
              <td className="sub">{c.description || '—'}</td>
              <td><code className="url">{c.url}</code></td>
              <td><span className={`badge ${c.enabled ? 'ok' : ''}`}>{c.enabled ? tt('events.enabled') : tt('events.disabled')}</span></td>
              <td><Menu label={tt('admin.actionsFor', { name: `/${c.name}` })} trigger={<span>{tt('admin.actions')}</span>} items={[
                { label: tt('bots.edit'), onSelect: () => setForm(c) },
                { label: tt('events.rotate'), onSelect: () => void run(async () => { setSecret((await api.admin.rotateSlashCommandSecret(c.id)).secret); }, tt('bots.secretRotated')) },
                { label: c.enabled ? tt('events.disable') : tt('events.enable'), hidden: !c.enabled && !active,
                  onSelect: () => void run(async () => { await api.admin.updateSlashCommand(c.id, { enabled: !c.enabled }); await load(); }) },
                { label: tt('common.delete'), danger: true, onSelect: () => setRemove(c) },
              ]} /></td>
            </tr>
          ))}</tbody></table></div>
      )}
      {remove && <ConfirmDialog title={tt('cmds.deleteTitle')} body={tt('cmds.deleteBody', { name: `/${remove.name}` })} confirmLabel={tt('common.delete')} danger onClose={() => setRemove(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.deleteSlashCommand(remove.id); await load(); }, tt('cmds.deleted'))) setRemove(null); }} />}
    </Dialog>
  );
}

function CommandForm({ botId, cmd, reserved, onClose, onSaved }: { botId: string; cmd: SlashCommand | null; reserved: string[]; onClose: () => void; onSaved: (secret: string | null) => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [name, setName] = useState(cmd?.name ?? '');
  const [description, setDescription] = useState(cmd?.description ?? '');
  const [usage, setUsage] = useState(cmd?.usage_hint ?? '');
  const [url, setUrl] = useState(cmd?.url ?? 'https://');
  const [busy, setBusy] = useState(false);
  const n = name.trim().replace(/^\//, '').toLowerCase();
  const nameOk = /^[a-z0-9_-]{1,32}$/.test(n) && !reserved.includes(n);
  const valid = (cmd || nameOk) && /^https?:\/\/[^/\s]+/.test(url.trim());
  return (
    <Dialog title={cmd ? tt('cmds.editTitle', { name: `/${cmd.name}` }) : tt('cmds.new')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!valid} onClick={async () => {
        setBusy(true); let secret: string | null = null;
        const body = { url: url.trim(), description: description.trim(), usage_hint: usage.trim() };
        const ok = await run(async () => {
          if (cmd) await api.admin.updateSlashCommand(cmd.id, body);
          else secret = (await api.admin.createSlashCommand({ bot_id: botId, name: n, ...body })).secret;
        }, cmd ? tt('common.saved') : tt('common.created'));
        setBusy(false); if (ok) onSaved(secret);
      }}>{cmd ? tt('common.save') : tt('common.create')}</Button></>}>
      {!cmd && <Field label={tt('cmds.name')} hint={n && reserved.includes(n) ? tt('err.COMMAND_NAME_TAKEN') : tt('cmds.nameHint')}>
        {(id) => <input id={id} value={name} maxLength={33} placeholder="deploy" onChange={(e) => setName(e.target.value)} />}</Field>}
      <Field label={tt('cmds.description')}>{(id) => <input id={id} value={description} maxLength={100} onChange={(e) => setDescription(e.target.value)} />}</Field>
      <Field label={tt('cmds.usage')} hint={tt('cmds.usageHint')}>{(id) => <input id={id} value={usage} maxLength={100} placeholder="[branch]" onChange={(e) => setUsage(e.target.value)} />}</Field>
      <Field label={tt('events.url')} hint={tt('cmds.urlHint')}>{(id) => <input id={id} type="url" value={url} maxLength={2000} onChange={(e) => setUrl(e.target.value)} />}</Field>
      <p className="note">{tt('cmds.privacy')}</p>
    </Dialog>
  );
}
