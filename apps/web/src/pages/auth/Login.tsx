import { type FormEvent, useEffect, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { brand } from '../../brand.generated';
import { Button, Field } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { api } from '../../lib/api';
import { AuthLayout } from './AuthLayout';

export function safeNext(next: string | null): string {
  return next && next.startsWith('/') && !next.startsWith('//') ? next : '/';
}

export function LoginPage() {
  const tt = useT();
  const nav = useNavigate();
  const [sp] = useSearchParams();
  const next = safeNext(sp.get('next'));
  const [ws, setWs] = useState<string>(brand.name);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [challenge, setChallenge] = useState<string | null>(null);
  const [code, setCode] = useState('');
  const [recovery, setRecovery] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => { api.workspacePublic().then((w) => setWs(w.name), () => {}); }, []);

  const done = (r: { must_change_password?: boolean }) => nav(r.must_change_password ? '/change-password' : next, { replace: true });

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true); setError(null);
    try {
      if (!challenge) {
        const r = await api.auth.login({ email: email.trim(), password, device_label: navigator.userAgent.slice(0, 60) });
        if (r.status === 'totp_required' && r.challenge) setChallenge(r.challenge);
        else done(r);
      } else {
        const r = await api.auth.loginTotp(recovery ? { challenge, recovery_code: code.trim() } : { challenge, code: code.trim() });
        done(r);
      }
    } catch (err) {
      setError(errorText(tt, err));
    } finally { setBusy(false); }
  }

  if (challenge) {
    return (
      <AuthLayout title={tt('auth.totpTitle')} sub={recovery ? undefined : tt('auth.totpHint')}>
        <form onSubmit={submit}>
          {error && <div className="auth-error" role="alert">{error}</div>}
          <Field label={recovery ? tt('auth.recoveryCode') : tt('auth.code')}>
            {(id) => <input id={id} autoFocus autoComplete="one-time-code" inputMode={recovery ? 'text' : 'numeric'} value={code} onChange={(e) => setCode(e.target.value)} required />}
          </Field>
          <Button type="submit" variant="primary" busy={busy}>{tt('auth.verify')}</Button>
          <div className="auth-links"><button type="button" className="link-btn" onClick={() => { setRecovery(!recovery); setCode(''); setError(null); }}>{recovery ? tt('auth.useCode') : tt('auth.useRecovery')}</button></div>
        </form>
      </AuthLayout>
    );
  }
  return (
    <AuthLayout title={tt('auth.signInTitle', { workspace: ws })}>
      <form onSubmit={submit}>
        {error && <div className="auth-error" role="alert">{error}</div>}
        <Field label={tt('auth.email')}>{(id) => <input id={id} type="email" autoComplete="username" autoFocus value={email} onChange={(e) => setEmail(e.target.value)} required />}</Field>
        <Field label={tt('auth.password')}>{(id) => <input id={id} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />}</Field>
        <Button type="submit" variant="primary" busy={busy}>{tt('auth.signIn')}</Button>
        <div className="auth-links"><Link to="/forgot">{tt('auth.forgot')}</Link></div>
      </form>
    </AuthLayout>
  );
}
