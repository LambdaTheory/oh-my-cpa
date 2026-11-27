import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingManagedSettingsGroup } from '../src/components/settings/LendingManagedSettings';
import type { LendingManagedSettings } from '../src/api/lendingManaged';

vi.mock('../src/api/lendingManaged', () => ({
  fetchLendingManagedSettings: vi.fn(),
  saveLendingManagedSettings: vi.fn(),
}));

import { fetchLendingManagedSettings, saveLendingManagedSettings } from '../src/api/lendingManaged';

const fetchMock = vi.mocked(fetchLendingManagedSettings);
const saveMock = vi.mocked(saveLendingManagedSettings);

function settings(overrides: Partial<LendingManagedSettings> = {}): LendingManagedSettings {
  return { enabled: false, enabled_source: 'web', web_enabled: false, notification_level: 'all', ...overrides };
}

function renderGroup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <I18nProvider><AntdApp><LendingManagedSettingsGroup /></AntdApp></I18nProvider>
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent: () => false,
  }));
  fetchMock.mockReset();
  saveMock.mockReset();
  fetchMock.mockResolvedValue(settings());
  saveMock.mockImplementation(async (next) => settings({ ...next, web_enabled: next.enabled }));
});

describe('the managed-lending settings group', () => {
  it('starts off and sends every adjustment by default, with one sentence of explanation', async () => {
    renderGroup();
    const toggle = await screen.findByRole('switch');
    await waitFor(() => expect((toggle as HTMLButtonElement).disabled).toBe(false));
    expect(toggle.getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText('打开后，额度拆借页才有这两个按钮；会修改凭证的优先级这一个数')).toBeTruthy();
    expect((screen.getByRole('radio', { name: '每次调节都发' }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByText('额度拆借')).toBeTruthy();
  });

  it('writes the switch without changing the notification level', async () => {
    renderGroup();
    const toggle = await screen.findByRole('switch');
    await waitFor(() => expect((toggle as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(toggle);
    await waitFor(() => expect(saveMock).toHaveBeenCalled());
    expect(saveMock.mock.calls[0][0]).toEqual({ enabled: true, notification_level: 'all' });
  });

  it('writes the notification level without changing the switch', async () => {
    renderGroup();
    const toggle = await screen.findByRole('switch');
    await waitFor(() => expect((toggle as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByText('只在暂停或出错时发'));
    await waitFor(() => expect(saveMock).toHaveBeenCalled());
    expect(saveMock.mock.calls[0][0]).toEqual({ enabled: false, notification_level: 'pause_failure' });
  });

  it('cannot be turned on when the deployment forced it off, and says why', async () => {
    fetchMock.mockResolvedValue(settings({ enabled_source: 'env_force_off' }));
    renderGroup();
    const toggle = await screen.findByRole('switch') as HTMLButtonElement;
    await screen.findByText('已被部署设置关闭');
    expect(toggle.disabled).toBe(true);
  });

  it('shows the web-saved value while a deployment forces the feature on', async () => {
    fetchMock.mockResolvedValue(settings({ enabled: true, enabled_source: 'env_force_on', web_enabled: false }));
    renderGroup();
    const toggle = await screen.findByRole('switch') as HTMLButtonElement;
    await waitFor(() => expect(toggle.disabled).toBe(true));
    expect(toggle.getAttribute('aria-checked')).toBe('false');
  });

  it('names a deployment force-off when a save is refused', async () => {
    const { ApiError } = await import('../src/api/client');
    saveMock.mockRejectedValueOnce(new ApiError('forced', 409, { code: 'lending_env_forced' }));
    renderGroup();
    const toggle = await screen.findByRole('switch');
    await waitFor(() => expect((toggle as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(toggle);
    expect(await screen.findByText('部署设置已强关，网页改不了')).toBeTruthy();
  });

  it('states a failed read and offers a retry', async () => {
    fetchMock.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(settings());
    renderGroup();
    expect(await screen.findByText('暂时读不到额度拆借设置')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /重\s*试/ }));
    await waitFor(() => expect((screen.getByRole('switch') as HTMLButtonElement).disabled).toBe(false));
  });
});
