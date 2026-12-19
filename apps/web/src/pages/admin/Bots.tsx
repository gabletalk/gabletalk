import { BOT_SCOPES, type Bot, type BotScope, type BotToken } from '@app/client-sdk';
import { useCallback, useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { GuestTag } from '../../components/GuestTag';
import { BotCommandsDialog } from './BotCommands';
import { BotEventsDialog } from './BotEvents';
import { Button, ConfirmDialog, Dialog, EmptyState, Field, Menu } from '../../components/ui';
import { useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, PageHead, SecretDialog, useRun } from './kit';

/** i18n key of a scope's label; scopes contain ':' which i18n keys avoid. */
export const scopeKey = (s: BotScope) => `bots.scope_${s.replace(':', '_')}`;

/** Bot accounts and API tokens. Admins and owners. */
export function BotsPage() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [items, setItems] = useState<Bot[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [edit, setEdit] = useState<Bot | 'new' | null>(null);
  const [tokensOf, setTokensOf] = useState<string | null>(null);
  const [deactivate, setDeactivate] = useState<Bot | null>(null);
  const [eventsOf, setEventsOf] = useState<string | null>(null);
  const [commandsOf, setCommandsOf] = useState<string | null>(null);
  const load = useCallback(async () => {
    setLoading(true); setError(null);
    try { setItems((await api.admin.bots()).items); } catch (e) { setError(e); } finally { setLoading(false); }
  }, [api]);
  useEffect(() => { void load(); }, [load]);
  const open = items.find((b) => b.user.id === tokensOf) ?? null;
  return (
    <>
      <PageHead title={tt('bots.title')} sub={tt('bots.intro')} actions={<Button variant="primary" onClick={() => setEdit('new')}><Icon name="add" size={14} />{tt('bots.new')}</Button>} />
      <ListState loading={loading} error={error} reload={() => void load()} count={items.length} empty={null}>
        {items.length === 0 ? (loading ? null : <EmptyState title={tt('bots.empty')} text={tt('bots.emptyHint')} action={<Button variant="primary" onClick={() => setEdit('new')}><Icon name="add" size={14} />{tt('bots.new')}</Button>} />) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('bots.name')}</th><th>{tt('bots.description')}</th><th>{tt('admin.status')}</th><th>{tt('bots.tokens')}</th><th>{tt('admin.created')}</th><th /></tr></thead>
            <tbody>{items.map((b) => {
              const active = b.user.status === 'active';
              const live = b.tokens.filter((t) => !t.revoked_at).length;
              return (
                <tr key={b.user.id}>
                  <td><b>{b.user.display_name}</b><GuestTag kind="bot" /></td>
                  <td className="sub">{b.description || '—'}</td>
                  <td><span className={`badge ${active ? 'ok' : ''}`}>{active ? tt('admin.active') : tt('admin.deactivated')}</span></td>
                  <td><Button variant="ghost" onClick={() => setTokensOf(b.user.id)}>{tt('bots.activeTokens', { n: live })}</Button></td>
                  <td>{dateTime(b.created_at)}</td>
                  <td><Menu label={tt('admin.actionsFor', { name: b.user.display_name })} trigger={<span>{tt('admin.actions')}</span>} items={[
                    { label: tt('bots.tokens'), onSelect: () => setTokensOf(b.user.id) },
                    { label: tt('events.menu'), onSelect: () => setEventsOf(b.user.id) },
                    { label: tt('cmds.menu'), onSelect: () => setCommandsOf(b.user.id) },
                    { label: tt('bots.edit'), onSelect: () => setEdit(b) },
                    { label: tt('admin.reactivate'), hidden: active, onSelect: () => void run(async () => { await api.admin.reactivateBot(b.user.id); await load(); }) },
                    { label: tt('admin.deactivate'), danger: true, hidden: !active, onSelect: () => setDeactivate(b) },
                  ]} /></td>
                </tr>
              );
            })}</tbody></table></div>
        )}
      </ListState>
      {edit && <EditDialog bot={edit === 'new' ? null : edit} onClose={() => setEdit(null)} onSaved={(b) => { setEdit(null); void load(); if (edit === 'new') setTokensOf(b.user.id); }} />}
      {eventsOf && items.find((b) => b.user.id === eventsOf) && <BotEventsDialog bot={items.find((b) => b.user.id === eventsOf)!} onClose={() => setEventsOf(null)} />}
      {commandsOf && items.find((b) => b.user.id === commandsOf) && <BotCommandsDialog bot={items.find((b) => b.user.id === commandsOf)!} onClose={() => setCommandsOf(null)} />}
      {open && <TokensDialog bot={open} onClose={() => setTokensOf(null)} onChanged={() => void load()} />}
      {deactivate && <ConfirmDialog title={tt('bots.deactivateTitle', { name: deactivate.user.display_name })} body={tt('bots.deactivateBody')} confirmLabel={tt('admin.deactivate')} danger onClose={() => setDeactivate(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.deactivateBot(deactivate.user.id); await load(); })) setDeactivate(null); }} />}
    </>
  );
}

function EditDialog({ bot, onClose, onSaved }: { bot: Bot | null; onClose: () => void; onSaved: (b: Bot) => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [name, setName] = useState(bot?.user.display_name ?? '');
  const [desc, setDesc] = useState(bot?.description ?? '');
  const [busy, setBusy] = useState(false);
  const save = async () => {
    setBusy(true);
    let out: Bot | null = null;
    const ok = await run(async () => {
      const b = { display_name: name.trim(), description: desc.trim() };
      out = (bot ? await api.admin.updateBot(bot.user.id, b) : await api.admin.createBot(b)).bot;
    }, bot ? tt('common.saved') : tt('common.created'));
    setBusy(false);
    if (ok && out) onSaved(out);
  };
  return (
    <Dialog title={bot ? tt('bots.editTitle', { name: bot.user.display_name }) : tt('bots.new')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!name.trim()} onClick={() => void save()}>{bot ? tt('common.save') : tt('common.create')}</Button></>}>
      <Field label={tt('bots.name')}>{(id) => <input id={id} value={name} maxLength={80} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={tt('bots.description')} hint={tt('bots.descriptionHint')}>{(id) => <textarea id={id} rows={2} value={desc} maxLength={250} onChange={(e) => setDesc(e.target.value)} />}</Field>
    </Dialog>
  );
}

function TokensDialog({ bot, onClose, onChanged }: { bot: Bot; onClose: () => void; onChanged: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [issuing, setIssuing] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);
  const [revoke, setRevoke] = useState<BotToken | null>(null);
  const active = bot.user.status === 'active';
  if (secret) return <SecretDialog title={tt('bots.tokenSecret')} hint={tt('bots.tokenShownOnce')} url={secret} onClose={() => setSecret(null)} />;
  if (issuing) return <IssueDialog bot={bot} onClose={() => setIssuing(false)} onIssued={(s) => { setIssuing(false); setSecret(s); onChanged(); }} />;
  return (
    <Dialog title={tt('bots.tokensTitle', { name: bot.user.display_name })} wide onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.close')}</Button>
      {active && <Button variant="primary" onClick={() => setIssuing(true)}><Icon name="add" size={14} />{tt('bots.newToken')}</Button>}</>}>
      {!active && <p className="note warn">{tt('bots.inactiveNote')}</p>}
      {bot.tokens.length === 0 ? <p className="sub">{tt('bots.noTokens')}</p> : (
        <div className="tbl-wrap"><table className="tbl">
          <thead><tr><th>{tt('bots.tokenName')}</th><th>{tt('bots.scopes')}</th><th>{tt('admin.created')}</th><th>{tt('admin.lastUsed')}</th><th /></tr></thead>
          <tbody>{bot.tokens.map((t) => (
            <tr key={t.id}>
              <td>{t.name}</td>
              <td className="sub">{t.scopes.map((s) => tt(scopeKey(s))).join(', ')}</td>
              <td>{dateTime(t.created_at)}</td>
              <td>{t.last_used_at ? dateTime(t.last_used_at) : tt('admin.never')}</td>
              <td>{t.revoked_at ? <span className="badge">{tt('bots.revoked')}</span> : <Button variant="ghost" onClick={() => setRevoke(t)}>{tt('admin.revoke')}</Button>}</td>
            </tr>
          ))}</tbody></table></div>
      )}
      {revoke && <ConfirmDialog title={tt('bots.revokeTitle', { name: revoke.name })} body={tt('bots.revokeBody')} confirmLabel={tt('admin.revoke')} danger onClose={() => setRevoke(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.revokeBotToken(bot.user.id, revoke.id); onChanged(); })) setRevoke(null); }} />}
    </Dialog>
  );
}

function IssueDialog({ bot, onClose, onIssued }: { bot: Bot; onClose: () => void; onIssued: (secret: string) => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [name, setName] = useState('');
  const [scopes, setScopes] = useState<BotScope[]>(['messages:read', 'messages:write', 'conversations:read']);
  const [busy, setBusy] = useState(false);
  const toggle = (s: BotScope, on: boolean) => setScopes((x) => (on ? [...x, s] : x.filter((y) => y !== s)));
  return (
    <Dialog title={tt('bots.newTokenFor', { name: bot.user.display_name })} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!name.trim() || scopes.length === 0} onClick={async () => {
        setBusy(true); let s = '';
        const ok = await run(async () => { s = (await api.admin.createBotToken(bot.user.id, { name: name.trim(), scopes })).secret; }, tt('common.created'));
        setBusy(false); if (ok) onIssued(s);
      }}>{tt('bots.issue')}</Button></>}>
      <Field label={tt('bots.tokenName')} hint={tt('bots.tokenNameHint')}>{(id) => <input id={id} value={name} maxLength={80} onChange={(e) => setName(e.target.value)} />}</Field>
      <fieldset className="scopes">
        <legend>{tt('bots.scopes')}</legend>
        {BOT_SCOPES.map((s) => (
          <label key={s} className="check"><input type="checkbox" checked={scopes.includes(s)} onChange={(e) => toggle(s, e.target.checked)} />
            <span>{tt(scopeKey(s))} <code className="sub">{s}</code></span></label>
        ))}
      </fieldset>
      <p className="note">{tt('bots.scopesHint')}</p>
    </Dialog>
  );
}
