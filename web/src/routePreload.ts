import {
  loadUsageEventsPage,
  loadPricingPage,
  loadProvidersPage,
  loadApiKeysPage,
  loadRepoKeysPage,
  loadDashboardPage,
  loadInsightsPage,
  loadAgentPage,
  loadPlaygroundPage,
  loadModelSquarePage,
  loadModelGroupsPage,
  loadLogsPage,
  loadAuditPage,
  loadConfigPage,
  loadOAuthManagementPage,
  loadQuotaLendingPage,
  loadSubscriptionAdvicePage,
  loadLegacyOAuthManagementRedirect,
  loadSystemPage,
  loadPluginsPage,
  loadPluginPageHost,
  loadOmcSettingsPage,
} from './routePages';
import { QUOTA_LENDING_PATH } from './types/quotaLendingMount';
import { SUBSCRIPTION_ADVICE_PATH } from './types/subscriptionAdviceMount';

const ROUTE_LOADERS: Record<string, () => Promise<unknown>> = {
  '/usage/events': loadUsageEventsPage,
  '/pricing': loadPricingPage,
  '/ai-providers': loadProvidersPage,
  '/api-keys': loadApiKeysPage,
  '/repo-keys': loadRepoKeysPage,
  '/dashboard': loadDashboardPage,
  '/insights': loadInsightsPage,
  '/agent': loadAgentPage,
  '/playground': loadPlaygroundPage,
  '/model-square': loadModelSquarePage,
  '/model-groups': loadModelGroupsPage,
  '/logs': loadLogsPage,
  '/audit': loadAuditPage,
  '/config': loadConfigPage,
  '/oauth-management': loadOAuthManagementPage,
  [QUOTA_LENDING_PATH]: loadQuotaLendingPage,
  [SUBSCRIPTION_ADVICE_PATH]: loadSubscriptionAdvicePage,
  '/auth-files': loadLegacyOAuthManagementRedirect,
  '/system': loadSystemPage,
  '/plugins': loadPluginsPage,
  '/plugins/store': loadPluginsPage,
  '/omc-settings': loadOmcSettingsPage,
};

export function preloadRoute(path: string): void {
  // Code only: intent must not send authenticated reads or mount a page's effects.
  // A plugin's page has a route per plugin, all served by one module.
  const loadRoute = path.startsWith('/plugin-pages/') ? loadPluginPageHost : ROUTE_LOADERS[path];
  if (loadRoute) void loadRoute().catch(() => undefined);
}
