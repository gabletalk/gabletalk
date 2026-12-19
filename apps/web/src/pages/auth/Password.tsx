import { type FormEvent, useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { Button, Field } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { api } from '../../lib/api';
import { AuthLayout } from './AuthLayout';

export function ForgotPage() {
  const tt = useT();
  const [email, setEmail] = useState('');
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true); setMsg(null);
    try {
      await api.auth.forgotPassword(email.trim());
      setMsg({ ok: true, text: tt('auth.forgotSent') });
    } catch (err) {
      setMsg({ ok: false, text: (err as { code?: string }).code === 'SMTP_NOT_CONFIGURED' ? tt('auth.forgotNoSmtp') : errorText(tt, err) });
    } finally { setBusy(false); }
  }
  return (
    <AuthLayout title={tt('auth.forgotTitle')} sub={tt('auth.forgotSub')} footer={<div className="auth-links"><Link to="/login">{tt('auth.backToSignIn')}</Link></div>}>
      <form onSubmit={submit}>
        {msg && <div className={msg.ok ? 'auth-ok' : 'auth-error'} role={msg.ok ? 'status' : 'alert'}>{msg.text}</div>}
        <Field label={tt('auth.email')}>{(id) => <input id={id} type="email" autoFocus value={email} onChange={(e) => setEmail(e.target.value)} required />}</Field>
        <Button type="submit" variant="primary" busy={busy}>{tt('auth.sendLink')}</Button>
      </form>
    </AuthLayout>
  );
}

export function ResetPage() {
  const tt = useT();
  const [sp] = useSearchParams();
  // The server emails /reset-password/{token}; /reset?token= is kept for compatibility.
  const params = useParams();
  const token = params.token ?? sp.get('token') ?? '';
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (pw !== pw2) return setError(tt('auth.passwordMismatch'));
    setBusy(true); setError(null);
    try { await api.auth.resetPassword({ token, new_password: pw }); setDone(true); } catch (err) { setError(errorText(tt, err)); } finally { setBusy(false); }
  }
  const back = <div className="auth-links"><Link to="/login">{tt('auth.backToSignIn')}</Link></div>;
  if (!token) return <AuthLayout title={tt('auth.resetTitle')} footer={back}><div className="auth-error" role="alert">{tt('auth.resetMissing')}</div></AuthLayout>;
  if (done) return <AuthLayout title={tt('auth.resetTitle')} footer={back}><div className="auth-ok" role="status">{tt('auth.resetDone')}</div></AuthLayout>;
  return (
    <AuthLayout title={tt('auth.resetTitle')} footer={back}>
      <form onSubmit={submit}>
        {error && <div className="auth-error" role="alert">{error}</div>}
        <Field label={tt('auth.newPassword')}>{(id) => <input id={id} type="password" autoComplete="new-password" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} required />}</Field>
        <Field label={tt('auth.confirmPassword')}>{(id) => <input id={id} type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} required />}</Field>
        <Button type="submit" variant="primary" busy={busy}>{tt('auth.setPassword')}</Button>
      </form>
    </AuthLayout>
  );
}

export function ChangePasswordPage() {
  const tt = useT();
  const nav = useNavigate();
  const [cur, setCur] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (pw !== pw2) return setError(tt('auth.passwordMismatch'));
    setBusy(true); setError(null);
    try {
      await api.auth.changePassword({ current_password: cur, new_password: pw });
      // Accounts made by `app admin create-owner` start on UTC; adopt the browser's zone once.
      try {
        const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
        const me = await api.me.get();
        if (tz && me.user.timezone === 'UTC' && tz !== 'UTC') await api.me.update({ timezone: tz });
      } catch { /* best effort */ }
      window.location.assign('/');
    } catch (err) { setError(errorText(tt, err)); setBusy(false); }
  }
  return (
    <AuthLayout title={tt('auth.changeTitle')} sub={tt('auth.changeSub')} footer={<div className="auth-links"><button className="link-btn" onClick={async () => { try { await api.auth.logout(); } catch { /* ignore */ } nav('/login'); }}>{tt('auth.signOut')}</button></div>}>
      <form onSubmit={submit}>
        {error && <div className="auth-error" role="alert">{error}</div>}
        <Field label={tt('auth.currentPassword')}>{(id) => <input id={id} type="password" autoComplete="current-password" autoFocus value={cur} onChange={(e) => setCur(e.target.value)} required />}</Field>
        <Field label={tt('auth.newPassword')}>{(id) => <input id={id} type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} required />}</Field>
        <Field label={tt('auth.confirmPassword')}>{(id) => <input id={id} type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} required />}</Field>
        <Button type="submit" variant="primary" busy={busy}>{tt('auth.update')}</Button>
      </form>
    </AuthLayout>
  );
}
