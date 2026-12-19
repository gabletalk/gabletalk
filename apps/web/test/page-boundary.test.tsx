import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { PageBoundary } from '../src/components/ErrorBoundary';

function Boom(): never { throw new Error('boom'); }

describe('PageBoundary', () => {
  it('shows a fallback with retry instead of unmounting the app', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    render(<MemoryRouter><div data-testid="shell"><PageBoundary><Boom /></PageBoundary></div></MemoryRouter>);
    expect(screen.getByTestId('shell')).toBeTruthy();
    expect(screen.getByRole('alert')).toBeTruthy();
    expect(screen.getAllByRole('button').length).toBe(2);
    spy.mockRestore();
  });
});
