import { type FormEvent, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { Button, ErrorBox, Field, Skeleton, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { api } from '../../lib/api';
import { AuthLayout } from './AuthLayout';

export function InvitePage() {
  const tt = useT();
  const nav = useNavigate();
  const { token = '' } = useParams();
  const inv = useAsync(() => api.auth.invite(token), [token]);
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (inv.loading) return <AuthLayout title={tt('common.loading')}><Skeleton rows={3} /></AuthLayout>;
  if (inv.error || !inv.data) {
    const gone = (inv.error as { code?: string })?.code === 'INVITE_INVALID';
    return (
      <AuthLayout title={tt('auth.inviteTitle', { workspace: '' }).trim()} footer={<div className="auth-links"><Link to="/login">{tt('auth.backToSignIn')}</Link></div>}>
        {gone ? <div className="auth-error" role="alert">{tt('auth.inviteInvalid')}</div> : <ErrorBox text={errorText(tt, inv.error)} onRetry={inv.reload} />}
      </AuthLayout>
    );
  }
  const invite = inv.data;
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true); setError(null);
    try {
      await api.auth.acceptInvite(token, { display_name: name.trim(), password, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone, ...(invite.email ? {} : { email: email.trim() }) });
      nav('/', { replace: true });
    } catch (err) { setError(errorText(tt, err)); } finally { setBusy(false); }
  }
  return (
    <AuthLayout title={tt('auth.inviteTitle', { workspace: invite.workspace_name })} sub={tt('auth.inviteSub', { role: tt(`common.${invite.role}`) })} footer={<div className="auth-links"><Link to="/login">{tt('auth.haveAccount')}</Link></div>}>
      <form onSubmit={submit}>
        {error && <div className="auth-error" role="alert">{error}</div>}
        <Field label={tt('auth.displayName')}>{(id) => <input id={id} autoFocus value={name} onChange={(e) => setName(e.target.value)} required maxLength={80} />}</Field>
        <Field label={tt('auth.email')}>{(id) => <input id={id} type="email" value={invite.email ?? email} onChange={(e) => setEmail(e.target.value)} disabled={!!invite.email} required />}</Field>
        <Field label={tt('auth.password')}>{(id) => <input id={id} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} required />}</Field>
        <Button type="submit" variant="primary" busy={busy}>{tt('auth.createAccount')}</Button>
      </form>
    </AuthLayout>
  );
}
