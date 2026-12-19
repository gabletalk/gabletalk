import type { ReactNode } from 'react';
import { brand } from '../../brand.generated';

export function AuthLayout({ title, sub, children, footer }: { title: string; sub?: string; children: ReactNode; footer?: ReactNode }) {
  return (
    <main className="auth-page">
      <div className="auth-card">
        <img className="logo" src={brand.logoUrl} alt={brand.name} />
        <h1>{title}</h1>
        {sub && <p className="sub">{sub}</p>}
        {children}
        {footer}
      </div>
    </main>
  );
}
