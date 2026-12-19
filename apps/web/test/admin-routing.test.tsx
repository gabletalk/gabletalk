import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import AdminApp from '../src/pages/admin/AdminApp';
import { AppContextProvider } from '../src/lib/app';
import { ToastProvider } from '../src/components/Toast';
import { ctx } from './helpers';

function Loc() { return <output data-testid="loc">{useLocation().pathname}</output>; }

function mount(path: string) {
  const api = { admin: { dashboard: vi.fn(() => new Promise(() => {})), members: vi.fn(() => new Promise(() => {})), invites: vi.fn(() => new Promise(() => {})) } };
  render(
    <MemoryRouter initialEntries={[path]}>
      <AppContextProvider value={ctx('owner', api)}><ToastProvider>
        <Routes><Route path="admin/*" element={<AdminApp />} /></Routes>
        <Loc />
      </ToastProvider></AppContextProvider>
    </MemoryRouter>,
  );
}

// Regression: relative links inside the `admin/*` splat route resolved against the
// full URL, so /admin/dashboard grew into /admin/dashboard/dashboard/... forever.
describe('admin routing', () => {
  it('redirects /admin to /admin/dashboard once', async () => {
    mount('/admin');
    await waitFor(() => expect(screen.getByTestId('loc').textContent).toBe('/admin/dashboard'));
  });
  it('sends unknown admin paths to /admin/dashboard', async () => {
    mount('/admin/dashboard/dashboard');
    await waitFor(() => expect(screen.getByTestId('loc').textContent).toBe('/admin/dashboard'));
  });
  it('side nav links are absolute', async () => {
    mount('/admin/dashboard');
    fireEvent.click(screen.getByRole('link', { name: 'Members' }));
    await waitFor(() => expect(screen.getByTestId('loc').textContent).toBe('/admin/members'));
  });
});
