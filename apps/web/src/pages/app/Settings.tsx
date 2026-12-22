import type { SessionInfo } from '@app/client-sdk';
import { type ReactNode, useEffect, useMemo, useState } from 'react';
import { Link, NavLink, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { brand } from '../../brand.generated';
import { Icon, type IconName } from '../../components/Icon';
import { useToast } from '../../components/Toast';
import { Avatar, Button, Dialog, ErrorBox, Field, Skeleton, Switch, useAsync } from '../../components/ui';
import { LOCALES, errorText, resolveLocale, setLocale, useLocale, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { ShortcutTable } from './Dialogs';
import { notifySoundAvailable, playNotifySound } from '../../lib/sound';
import { resolveAppearance } from '../../lib/theme';
import { notificationsSupported } from '../../lib/notifications';
import { getOpenAtLogin, setOpenAtLogin } from '../../lib/desktop';
import { dateTime } from '../../lib/time';
import { LICENSES } from '../../lib/licenses';
import { AIAppsSettings, MCPPrivacyNote, mcpAvailable } from './AIApps';

function Section({ title, desc, children }: { title: string; desc?: string; children: ReactNode }) {
  return <section className="fcard"><h2>{title}</h2>{desc && <p className="fdesc">{desc}</p>}{children}</section>;
}

function useSave() {
  const tt = useT();
  const toast = useToast();
  return async (fn: () => Promise<unknown>) => {
    try { await fn(); toast.push(tt('common.saved')); } catch (e) { toast.push(errorText(tt, e), { kind: 'error' }); }
  };
}

function Profile() {
  const tt = useT();
  const { me, updateMe, api } = useApp();
  const save = useSave();
  const [name, setName] = useState(me.display_name);
  const [title, setTitle] = useState(me.title ?? '');
  const [tz, setTz] = useState(me.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone);
  const [busy, setBusy] = useState(false);
  // supportedValuesOf omits "UTC" and may omit the stored zone; keep both selectable.
  const zones: string[] = useMemo(() => {
    const all = (Intl as unknown as { supportedValuesOf?: (k: string) => string[] }).supportedValuesOf?.('timeZone') ?? [];
    return [...new Set(['UTC', tz, ...all])];
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const dirty = name.trim() !== me.display_name || (title.trim() || null) !== (me.title?.trim() || null) || tz !== (me.timezone ?? tz);
  const reset = () => { setName(me.display_name); setTitle(me.title ?? ''); setTz(me.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone); };
  return (
    <>
      <section className="hero">
        <Avatar id={me.id} name={me.display_name} size={72} src={me.avatar_file_id ? api.files.inlineUrl(me.avatar_file_id) : undefined} />
        <div className="hero-who"><b>{me.display_name}</b><span>{[me.title, me.email].filter(Boolean).join(' · ')}</span></div>
        <label className="btn"><Icon name="image" size={15} />{tt('set.changeAvatar')}<input type="file" accept="image/*" hidden onChange={(e) => { const f = e.target.files?.[0]; if (f) void save(async () => { const up = await api.files.upload(f, 'avatar'); await updateMe({ avatar_file_id: up.id }); }); e.target.value = ''; }} /></label>
      </section>
      <Section title={tt('set.basicInfo')} desc={tt('set.basicInfoDesc')}>
        <div className="fgrid">
          <Field label={tt('auth.displayName')}>{(id) => <input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={80} />}</Field>
          <Field label={tt('set.jobTitle')}>{(id) => <input id={id} value={title} onChange={(e) => setTitle(e.target.value)} maxLength={80} />}</Field>
          <Field label={tt('auth.email')} hint={tt('set.emailManaged')}>{(id) => <input id={id} value={me.email} disabled />}</Field>
          <Field label={tt('set.timezone')}>{(id) => <select id={id} value={tz} onChange={(e) => setTz(e.target.value)}>{zones.map((z) => <option key={z}>{z}</option>)}</select>}</Field>
        </div>
        <div className="fact">
          <Button disabled={!dirty || busy} onClick={reset}>{tt('common.cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={!name.trim() || !dirty} onClick={async () => { setBusy(true); await save(() => updateMe({ display_name: name.trim(), title: title.trim() || null, timezone: tz })); setBusy(false); }}>{tt('set.saveChanges')}</Button>
        </div>
      </Section>
    </>
  );
}

function Sessions() {
  const tt = useT();
  const { api } = useApp();
  const save = useSave();
  const list = useAsync(() => api.auth.sessions(), []);
  return (
    <Section title={tt('set.sessions')}>
      {list.error ? <ErrorBox text={errorText(tt, list.error)} onRetry={list.reload} /> : list.loading ? <Skeleton rows={3} /> : (
        <>
          {list.data!.items.map((s: SessionInfo) => (
            <div key={s.id} className="list-row">
              <div className="grow"><div>{s.device_label || s.client} {s.current && <span className="badge ok">{tt('set.thisDevice')}</span>}</div><div className="sub">{tt('set.lastActive', { time: dateTime(s.last_seen_at) })}</div></div>
              {!s.current && <Button onClick={() => save(async () => { await api.auth.revokeSession(s.id); list.reload(); })}>{tt('set.signOutDevice')}</Button>}
            </div>
          ))}
          {list.data!.items.length > 1 && <Button style={{ marginBlockStart: 12 }} onClick={() => save(async () => { await api.auth.revokeOthers(); list.reload(); })}>{tt('set.signOutOthers')}</Button>}
        </>
      )}
    </Section>
  );
}

function TwoFactor() {
  const tt = useT();
  const { api } = useApp();
  const [sp] = useSearchParams();
  const st = useAsync(() => api.auth.twoFactor(), []);
  const [setup, setSetup] = useState<{ secret: string; otpauth_uri: string } | null>(null);
  const [code, setCode] = useState('');
  const [codes, setCodes] = useState<string[] | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [off, setOff] = useState(false);
  const [pw, setPw] = useState('');
  const save = useSave();
  const startSetup = () => api.auth.twoFactorSetup().then(setSetup, (e) => setErr(errorText(tt, e)));
  useEffect(() => { if (sp.get('enroll') && st.data && !st.data.enabled && !setup) void startSetup(); }, [st.data]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <Section title={tt('set.twofa')}>
      {st.error ? <ErrorBox text={errorText(tt, st.error)} onRetry={st.reload} /> : st.loading ? <Skeleton rows={2} /> : st.data!.enabled ? (
        <>
          <p>{tt('set.twofaOn', { n: st.data!.recovery_codes_remaining })}</p>
          <Button onClick={() => setOff(true)} disabled={st.data!.required}>{tt('set.twofaDisable')}</Button>
          {st.data!.required && <p className="sub">{tt('set.twofaRequired')}</p>}
        </>
      ) : setup ? (
        <div>
          <p>{tt('set.twofaScan')}</p>
          <div className="code-box" aria-label={tt('set.twofaSecret')}>{setup.secret}</div>
          <p className="sub"><a href={setup.otpauth_uri}>{tt('set.twofaOpen')}</a></p>
          {err && <div className="field-error" role="alert">{err}</div>}
          <Field label={tt('auth.code')}>{(id) => <input id={id} inputMode="numeric" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} />}</Field>
          <Button variant="primary" onClick={() => api.auth.twoFactorEnable(code.trim()).then((r) => { setCodes(r.recovery_codes); setSetup(null); st.reload(); }, (e) => setErr(errorText(tt, e)))}>{tt('auth.verify')}</Button>
        </div>
      ) : (
        <><p>{st.data!.required ? tt('set.twofaMustEnable') : tt('set.twofaOff')}</p><Button variant="primary" onClick={startSetup}>{tt('set.twofaEnable')}</Button>{err && <div className="field-error" role="alert">{err}</div>}</>
      )}
      {codes && (
        <Dialog title={tt('set.recoveryTitle')} onClose={() => setCodes(null)} footer={<Button variant="primary" onClick={() => setCodes(null)}>{tt('common.done')}</Button>}>
          <p>{tt('set.recoveryHint')}</p><div className="code-box">{codes.join('\n')}</div>
        </Dialog>
      )}
      {off && (
        <Dialog title={tt('set.twofaDisable')} onClose={() => setOff(false)} footer={<><Button onClick={() => setOff(false)}>{tt('common.cancel')}</Button><Button variant="danger" onClick={() => save(async () => { await api.auth.twoFactorDisable({ password: pw, code: code.trim() }); setOff(false); st.reload(); })}>{tt('set.twofaDisable')}</Button></>}>
          <Field label={tt('auth.password')}>{(id) => <input id={id} type="password" value={pw} onChange={(e) => setPw(e.target.value)} />}</Field>
          <Field label={tt('auth.code')}>{(id) => <input id={id} inputMode="numeric" value={code} onChange={(e) => setCode(e.target.value)} />}</Field>
        </Dialog>
      )}
    </Section>
  );
}

function Password() {
  const tt = useT();
  const { api } = useApp();
  const [cur, setCur] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [err, setErr] = useState<string | null>(null);
  const save = useSave();
  return (
    <Section title={tt('set.password')}>
      {err && <div className="field-error" role="alert">{err}</div>}
      <div className="fgrid">
      <Field label={tt('auth.currentPassword')}>{(id) => <input id={id} type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} />}</Field>
      <Field label={tt('auth.newPassword')}>{(id) => <input id={id} type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} />}</Field>
      <Field label={tt('auth.confirmPassword')}>{(id) => <input id={id} type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} />}</Field>
      </div>
      <div className="fact">
        <Button variant="primary" disabled={!cur || !pw} onClick={() => { if (pw !== pw2) return setErr(tt('auth.passwordMismatch')); setErr(null); void save(async () => { await api.auth.changePassword({ current_password: cur, new_password: pw }); setCur(''); setPw(''); setPw2(''); }); }}>{tt('auth.update')}</Button>
      </div>
    </Section>
  );
}

function Appearance() {
  const tt = useT();
  const { prefs, updatePrefs, updateMe, workspace, me } = useApp();
  const locale = useLocale();
  const save = useSave();
  const ui = prefs.ui ?? {};
  const eff = resolveAppearance(ui, workspace);
  const setUi = (patch: Record<string, unknown>) => save(() => updatePrefs({ ui: { ...ui, ...patch } }));
  const sidebar = (ui.sidebar ?? {}) as { unread_first?: boolean };
  return (
    <>
      <Section title={tt('set.theme')} desc={tt('set.themeDesc')}>
        <div className="theme-cards" role="group" aria-label={tt('set.theme')}>
          {brand.themes.map((th) => (
            <button key={th.id} className="theme-card" aria-pressed={eff.theme === th.id} onClick={() => setUi({ theme: th.id })}>
              <div data-theme-id={th.id} data-mode={eff.mode} className="sw" aria-hidden>
                <i className="sw-side"><u /><u /><u /></i>
                <i className="sw-main"><u className="a" /><u /><u className="s" /></i>
              </div>
              <span className="lb">{th.name[locale] ?? th.name.en}{eff.theme === th.id && <Icon name="checkbox-circle" size={16} fill />}</span>
            </button>
          ))}
        </div>
        <div className="set-rows">
          <div className="set-row"><span>{tt('set.mode')}</span>
            <div className="seg" role="group" aria-label={tt('set.mode')}>
              {(['light', 'dark', 'system'] as const).map((m) => <button key={m} aria-pressed={(ui.mode ?? 'system') === m} onClick={() => setUi({ mode: m })}>{tt(`set.mode.${m}`)}</button>)}
            </div>
          </div>
          <div className="set-row"><span>{tt('set.density')}</span>
            <div className="seg" role="group" aria-label={tt('set.density')}>
              {(['comfortable', 'compact'] as const).map((d) => <button key={d} aria-pressed={eff.density === d} onClick={() => setUi({ density: d })}>{tt(`set.density.${d}`)}</button>)}
            </div>
          </div>
          <div className="set-row"><span>{tt('set.language')}</span>
            <select aria-label={tt('set.language')} value={LOCALES.some((l) => l.id === me.locale) ? locale : ''} onChange={(e) => { const v = e.target.value; setLocale(resolveLocale(v)); void save(() => updateMe({ locale: v })); }}>
              <option value="">{tt('set.languageAuto')}</option>
              {LOCALES.map((l) => <option key={l.id} value={l.id}>{l.label}</option>)}
            </select>
          </div>
        </div>
      </Section>
      <Section title={tt('set.behaviour')}>
        <div className="switch-row"><span>{tt('set.unreadFirst')}</span><Switch checked={!!sidebar.unread_first} label={tt('set.unreadFirst')} onChange={(v) => setUi({ sidebar: { ...sidebar, unread_first: v } })} /></div>
        <div className="switch-row"><span>{tt('set.enterSends')}</span><Switch checked={ui.send_on_enter !== false} label={tt('set.enterSends')} onChange={(v) => setUi({ send_on_enter: v })} /></div>
      </Section>
    </>
  );
}

export function dndUntil(kind: '30' | '60' | '120' | 'tomorrow', now = new Date()): { minutes?: number; until?: string } {
  if (kind !== 'tomorrow') return { minutes: Number(kind) };
  const d = new Date(now); d.setDate(d.getDate() + 1); d.setHours(8, 0, 0, 0);
  return { until: d.toISOString() };
}

/** Desktop app only: start with the computer (off unless the person turns it on). */
function DesktopApp() {
  const tt = useT();
  const save = useSave();
  const [on, setOn] = useState<boolean | null>(null);
  useEffect(() => { void getOpenAtLogin().then(setOn); }, []);
  if (on === null) return null;
  return (
    <Section title={tt('set.desktopApp')}>
      <div className="switch-row"><span>{tt('set.openAtLogin')}</span><Switch checked={on} label={tt('set.openAtLogin')} onChange={(v) => save(async () => { const r = await setOpenAtLogin(v); if (r !== null) setOn(r); })} /></div>
    </Section>
  );
}

function Notifications() {
  const tt = useT();
  const { api, prefs, updatePrefs, me, setMe } = useApp();
  const save = useSave();
  const [perm, setPerm] = useState(notificationsSupported() ? Notification.permission : 'denied');
  const [away, setAway] = useState(false);
  const sched = prefs.dnd_schedule ?? { enabled: false, days: [1, 2, 3, 4, 5], start: '22:00', end: '08:00' };
  const dnd = !!prefs.dnd_active || !!me.dnd_active;
  const [dndOn, setDndOn] = useState(dnd);
  useEffect(() => setDndOn(dnd), [dnd]);
  return (
    <>
      <Section title={tt('set.browserNotif')}>
        {!notificationsSupported() ? <p className="sub">{tt('set.notifUnsupported')}</p> : perm === 'granted' ? <p>{tt('set.notifOn')}</p> : perm === 'denied' ? <p className="sub">{tt('set.notifDenied')}</p> : (
          <Button variant="primary" onClick={() => Notification.requestPermission().then(setPerm)}>{tt('set.notifEnable')}</Button>
        )}
        <div className="switch-row"><span>{tt('set.notifPreview')}</span><Switch checked={prefs.notification_preview !== false} label={tt('set.notifPreview')} onChange={(v) => save(() => updatePrefs({ notification_preview: v }))} /></div>
        {notifySoundAvailable() && (
          // kept on this device (a key the server does not know, see client-sdk prefs.ts)
          <div className="switch-row"><span>{tt('set.notifSound')} <button className="link-btn" onClick={() => playNotifySound()}>{tt('set.notifSoundPlay')}</button></span>
            <Switch checked={prefs.ui?.sound !== false} label={tt('set.notifSound')} onChange={(v) => save(() => updatePrefs({ ui: { ...prefs.ui, sound: v } }))} /></div>
        )}
        <Field label={tt('set.defaultNotify')}>{(id) => (
          <select id={id} value={prefs.default_notify} onChange={(e) => save(() => updatePrefs({ default_notify: e.target.value }))} style={{ maxInlineSize: 300 }}>
            <option value="all">{tt('notify.all')}</option><option value="mentions">{tt('notify.mentions')}</option><option value="none">{tt('notify.none')}</option>
          </select>
        )}</Field>
      </Section>
      <Section title={tt('set.keywords')}>
        <p className="sub" style={{ marginBlockStart: 0 }}>{tt('set.keywordsHint')}</p>
        <KeywordsField value={prefs.keywords ?? []} onChange={(keywords) => save(() => updatePrefs({ keywords }))} />
      </Section>
      <DesktopApp />
      <Section title={tt('set.dnd')}>
        {dndOn ? <><p>{tt('set.dndOn')}</p><Button onClick={() => save(async () => { await api.me.clearDnd(); setDndOn(false); setMe({ ...me, dnd_active: false }); })}>{tt('set.dndEnd')}</Button></> : (
          <div className="toolbar">
            {([['30', 'set.dnd30'], ['60', 'set.dnd60'], ['120', 'set.dnd120'], ['tomorrow', 'set.dndTomorrow']] as const).map(([k, l]) => <Button key={k} onClick={() => save(async () => { await api.me.setDnd(dndUntil(k)); setDndOn(true); })}>{tt(l)}</Button>)}
          </div>
        )}
        <div className="switch-row" style={{ marginBlockStart: 12 }}><span>{tt('set.dndSchedule')}</span><Switch checked={sched.enabled} label={tt('set.dndSchedule')} onChange={(v) => save(() => updatePrefs({ dnd_schedule: { ...sched, enabled: v } }))} /></div>
        {sched.enabled && (
          <div className="form-grid">
            <Field label={tt('set.dndFrom')}>{(id) => <input id={id} type="time" value={sched.start} onChange={(e) => save(() => updatePrefs({ dnd_schedule: { ...sched, start: e.target.value } }))} />}</Field>
            <Field label={tt('set.dndTo')}>{(id) => <input id={id} type="time" value={sched.end} onChange={(e) => save(() => updatePrefs({ dnd_schedule: { ...sched, end: e.target.value } }))} />}</Field>
          </div>
        )}
        <div className="switch-row"><span>{tt('set.away')}</span><Switch checked={away} label={tt('set.away')} onChange={(v) => save(async () => { await api.me.setPresence(v ? 'away' : 'auto'); setAway(v); })} /></div>
      </Section>
    </>
  );
}

const MAX_KEYWORDS = 30;

/** Keyword alerts (PRD 3.6): type a word and press Enter (or a comma); × removes one. Saves each change. */
export function KeywordsField({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const tt = useT();
  const [draft, setDraft] = useState('');
  const add = (raw: string) => {
    const words = raw.split(/[,，、\n]/).map((w) => w.trim().replace(/\s+/g, ' ')).filter((w) => w && w.length <= 40);
    const next = [...value];
    for (const w of words) if (!next.some((k) => k.toLowerCase() === w.toLowerCase())) next.push(w);
    setDraft('');
    if (next.length !== value.length) onChange(next.slice(0, MAX_KEYWORDS));
  };
  const full = value.length >= MAX_KEYWORDS;
  return (
    <div className="keywords">
      {value.length > 0 && (
        <ul className="keyword-list" aria-label={tt('set.keywords')}>
          {value.map((k) => (
            <li key={k} className="chip">{k}<button className="icon-btn" aria-label={tt('set.keywordRemove', { word: k })} onClick={() => onChange(value.filter((x) => x !== k))}>×</button></li>
          ))}
        </ul>
      )}
      <input value={draft} maxLength={40} disabled={full} aria-label={tt('set.keywordAdd')} placeholder={full ? tt('set.keywordsFull') : tt('set.keywordPlaceholder')}
        onChange={(e) => { if (/[,，、]/.test(e.target.value)) add(e.target.value); else setDraft(e.target.value); }}
        onKeyDown={(e) => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) { e.preventDefault(); add(draft); } }}
        onBlur={() => { if (draft.trim()) add(draft); }}
        onPaste={(e) => { const t = e.clipboardData.getData('text'); if (/[,，、\n]/.test(t)) { e.preventDefault(); add(draft + t); } }} />
    </div>
  );
}

function Shortcuts() {
  const tt = useT();
  return <Section title={tt('shortcuts.title')}><ShortcutTable /></Section>;
}

function About() {
  const tt = useT();
  return <Section title={tt('set.about')}><p><Link to="/legal/privacy">{tt('legal.privacyTitle')}</Link></p><p><Link to="/legal/licenses">{tt('legal.licensesTitle')}</Link></p></Section>;
}

export function PrivacyPage() {
  const tt = useT();
  const nav = useNavigate();
  const { workspace } = useApp();
  const days = workspace.policies.retention_days ?? null;
  return (
    <div className="center"><header className="chead"><Button variant="ghost" onClick={() => nav(-1)}>{tt('common.back')}</Button><h1>{tt('legal.privacyTitle')}</h1></header>
      <div className="page"><div className="page-inner"><p>{tt('legal.privacy1')}</p><p>{tt('legal.privacy2')}</p><p>{tt('legal.privacy3')}</p>
        <p>{days === null ? tt('legal.privacyRetentionForever') : tt('legal.privacyRetention', { count: days })}</p>
        <MCPPrivacyNote />
        {workspace.privacy_notice_url && <p><a href={workspace.privacy_notice_url} target="_blank" rel="noopener noreferrer">{tt('legal.privacyNotice')}</a></p>}</div></div></div>
  );
}

export function LicensesPage() {
  const tt = useT();
  const nav = useNavigate();
  return (
    <div className="center"><header className="chead"><Button variant="ghost" onClick={() => nav(-1)}>{tt('common.back')}</Button><h1>{tt('legal.licensesTitle')}</h1></header>
      <div className="page"><div className="page-inner"><p className="sub">{tt('legal.licensesIntro')}</p>
        <div className="tbl-wrap"><table className="tbl"><thead><tr><th>{tt('legal.component')}</th><th>{tt('legal.license')}</th></tr></thead><tbody>{LICENSES.map((l) => <tr key={l.name}><td>{l.name}</td><td>{l.license}</td></tr>)}</tbody></table></div>
      </div></div></div>
  );
}

const TABS: Array<[string, string, IconName, () => ReactNode]> = [
  ['profile', 'set.profile', 'user-3', () => <Profile />],
  ['security', 'set.security', 'shield-keyhole', () => <><Password /><TwoFactor /><Sessions /></>],
  ['appearance', 'set.appearance', 'palette', () => <Appearance />],
  ['notifications', 'set.notifications', 'notification-3', () => <Notifications />],
  ['ai-apps', 'set.aiApps', 'link', () => <AIAppsSettings />],
  ['shortcuts', 'shortcuts.title', 'keyboard', () => <Shortcuts />],
  ['about', 'set.about', 'information', () => <About />],
];
const GROUPS: Array<[string, string[]]> = [['set.groupAccount', ['profile', 'security']], ['set.groupPrefs', ['appearance', 'notifications', 'ai-apps', 'shortcuts', 'about']]];

export function SettingsPage() {
  const tt = useT();
  const { tab = 'profile' } = useParams();
  const { workspace, isGuest } = useApp();
  // the AI apps tab only while the owner allows them
  const tabs = mcpAvailable(workspace, isGuest) ? TABS : TABS.filter((x) => x[0] !== 'ai-apps');
  const cur = tabs.find((x) => x[0] === tab) ?? tabs[0];
  return (
    <div className="center set-wrap">
      <nav className="set-nav" aria-label={tt('rail.settings')}>
        <h1>{tt('rail.settings')}</h1>
        {GROUPS.map(([g, keys]) => (
          <div key={g} className="set-grp">
            <div className="grp">{tt(g)}</div>
            {tabs.filter((x) => keys.includes(x[0])).map(([k, l, icon]) => (
              <NavLink key={k} to={`/settings/${k}`} className={`it ${k === cur[0] ? 'on' : ''}`} aria-current={k === cur[0] ? 'page' : undefined}>
                <Icon name={icon} size={17} fill={k === cur[0]} />{tt(l)}
              </NavLink>
            ))}
          </div>
        ))}
      </nav>
      <div className="set-body"><div className="set-inner">
        <h2 className="set-title">{tt(cur[1])}</h2>
        {cur[3]()}
      </div></div>
    </div>
  );
}
