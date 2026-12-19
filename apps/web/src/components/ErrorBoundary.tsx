import { Component, type ReactNode } from 'react';
import { useLocation } from 'react-router-dom';
import { useT } from '../i18n';
import { Icon } from './Icon';
import { Button, EmptyState } from './ui';

function Fallback({ onRetry }: { onRetry: () => void }) {
  const tt = useT();
  return (
    <div className="center" role="alert">
      <EmptyState icon={<Icon name="error-warning" size={28} />} title={tt('common.renderError')} text={tt('common.renderErrorHint')}
        action={<><Button onClick={onRetry}>{tt('common.retry')}</Button> <Button variant="ghost" onClick={() => window.location.reload()}>{tt('common.reload')}</Button></>} />
    </div>
  );
}

class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  componentDidCatch(err: unknown) { console.error('render error', err); }
  render() { return this.state.failed ? <Fallback onRetry={() => this.setState({ failed: false })} /> : this.props.children; }
}

/** Keeps a rendering error inside one page instead of blanking the whole app; resets on navigation. */
export function PageBoundary({ children }: { children: ReactNode }) {
  const { pathname } = useLocation();
  return <Boundary key={pathname}>{children}</Boundary>;
}
