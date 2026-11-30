import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingManagedTag } from '../src/pages/quota/managed/LendingManagedTag';
import type { LendingManagedState } from '../src/types/quota';

function renderTag(state?: LendingManagedState) {
  return render(<I18nProvider><LendingManagedTag state={state} /></I18nProvider>);
}

describe('the credential drawer managed tag', () => {
  it('says managed for both working states', () => {
    for (const state of ['running', 'idle'] as const) {
      const { container, unmount } = renderTag(state);
      expect(container.textContent).toBe('托管中');
      expect(container.querySelector('[data-lending-managed-tag]')?.getAttribute('data-lending-managed-tag')).toBe('running');
      unmount();
    }
  });

  it('says management is paused for a paused or failed provider', () => {
    for (const state of ['paused', 'failed'] as const) {
      const { container, unmount } = renderTag(state);
      expect(container.textContent).toBe('托管已暂停');
      expect(container.querySelector('[data-lending-managed-tag]')?.getAttribute('data-lending-managed-tag')).toBe('paused');
      unmount();
    }
  });

  it('renders nothing when the provider is not managed', () => {
    const { container } = renderTag('not_managed');
    expect(container.textContent).toBe('');
  });

  it('renders nothing when the state is absent', () => {
    const { container } = renderTag();
    expect(container.textContent).toBe('');
  });
});
