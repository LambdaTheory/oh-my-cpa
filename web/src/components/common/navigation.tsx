import {
  PuzzleOutlined,
  ShopOutlined,
  AuditOutlined,
  CloudServerOutlined,
  CodeSandboxOutlined,
  ControlOutlined,
  CreditCardOutlined,
  DashboardOutlined,
  DollarOutlined,
  HistoryOutlined,
  InfoCircleOutlined,
  InsightsOutlined,
  KeyOutlined,
  LoginOutlined,
  ProfileOutlined,
  RobotOutlined,
  SettingOutlined,
  BlockOutlined,
  AppstoreOutlined,
  BranchesOutlined,
  SwapOutlined,
} from '../icons';
import { PLUGIN_PAGE_ROUTE_PREFIX, type PluginPageEntry } from '../plugins/pluginPages';
import { isRenderableLogoURL } from '../../types/pluginOAuthProviders';
import { isDemoMode } from '../../types/demoMode';
import type { NavEntry, NavGroup } from '../../types/sidebarNav';
import { QUOTA_LENDING_NAV_LABEL_KEY, QUOTA_LENDING_PATH } from '../../types/quotaLendingMount';
import { SUBSCRIPTION_ADVICE_NAV_LABEL_KEY, SUBSCRIPTION_ADVICE_PATH } from '../../types/subscriptionAdviceMount';

export { PLUGIN_PAGE_ROUTE_PREFIX };

/**
 * The rail's fixed destinations, grouped the way the console reasons about them: what it runs,
 * the gateway in front of those models, what it observed, the capabilities the team builds on
 * top of them, and how it is controlled.
 *
 * The groups are a leaf model rather than the layout's own data so the settings page can list the
 * same entries the rail draws - the two must agree about what a rail entry is, or one of them
 * would offer a destination the other has never heard of.
 */
export const STATIC_NAV_GROUPS: readonly NavGroup[] = [
  {
    key: 'operate',
    labelKey: 'nav.group.operate',
    items: [
      { key: '/dashboard', labelKey: 'nav.dashboard', icon: <DashboardOutlined /> },
      { key: '/agent', labelKey: 'nav.agent', icon: <RobotOutlined /> },
      { key: '/playground', labelKey: 'nav.playground', icon: <CodeSandboxOutlined /> },
      { key: '/model-square', labelKey: 'nav.model_square', icon: <BlockOutlined /> },
    ],
  },
  {
    key: 'gateway',
    labelKey: 'nav.group.gateway',
    items: [
      // Upstream credentials first (provider keys, then OAuth accounts), then the keys
      // clients use to reach this gateway: the group reads in the direction a request
      // is authorised, rather than interleaving the two sides.
      { key: '/ai-providers', labelKey: 'nav.providers', icon: <CloudServerOutlined /> },
      // Authentication, credential management and quota are one credential-centred workspace.
      { key: '/oauth-management', labelKey: 'nav.auth_files', icon: <LoginOutlined /> },
      { key: '/api-keys', labelKey: 'nav.api_keys', icon: <KeyOutlined /> },
    ],
  },
  {
    key: 'observe',
    labelKey: 'nav.group.observe',
    items: [
      { key: '/insights', labelKey: 'nav.insights', icon: <InsightsOutlined /> },
      { key: '/usage/events', labelKey: 'nav.usage_events', icon: <HistoryOutlined /> },
      { key: '/pricing', labelKey: 'nav.pricing', icon: <DollarOutlined /> },
      { key: '/logs', labelKey: 'nav.logs', icon: <ProfileOutlined /> },
      { key: '/audit', labelKey: 'nav.audit', icon: <AuditOutlined /> },
    ],
  },
  {
    key: 'capabilities',
    labelKey: 'nav.group.capabilities',
    items: [
      // Mature first, newest last: a named set of models, one key per repository, the
      // cross-credential lending advice, then the subscription advice built on the same readings.
      { key: '/model-groups', labelKey: 'nav.model_groups', icon: <AppstoreOutlined /> },
      { key: '/repo-keys', labelKey: 'repo_keys.title', icon: <BranchesOutlined /> },
      { key: QUOTA_LENDING_PATH, labelKey: QUOTA_LENDING_NAV_LABEL_KEY, icon: <SwapOutlined /> },
      { key: SUBSCRIPTION_ADVICE_PATH, labelKey: SUBSCRIPTION_ADVICE_NAV_LABEL_KEY, icon: <CreditCardOutlined /> },
    ],
  },
  {
    key: 'control',
    labelKey: 'nav.group.control',
    items: [
      { key: '/config', labelKey: 'nav.config', icon: <ControlOutlined /> },
      { key: '/omc-settings', labelKey: 'nav.omc_settings', icon: <SettingOutlined /> },
      { key: '/system', labelKey: 'nav.system', icon: <InfoCircleOutlined /> },
    ],
  },
];

/**
 * The full rail model: the console's own groups plus the plugins group.
 *
 * Plugins are a group of their own: what is installed, the store, and then every page a
 * running plugin registered. A plugin's page is a destination in its own right, so it sits
 * in the navigation beside the console's pages rather than behind the plugin's row. The
 * plugins group sits before Control, so the console's own control surfaces stay last.
 */
export function buildNavGroups(pluginPages: readonly PluginPageEntry[]): NavGroup[] {
  const pluginGroup: NavGroup = {
    key: 'plugins',
    labelKey: 'nav.group.plugins',
    items: [
      { key: '/plugins', labelKey: 'nav.plugins', icon: <PuzzleOutlined /> },
      { key: '/plugins/store', labelKey: 'nav.plugin_store', icon: <ShopOutlined /> },
      ...pluginPages.map((page): NavEntry => ({
        key: page.route,
        labelKey: page.navLabel,
        isLiteralLabel: true,
        icon: isRenderableLogoURL(page.logo)
          ? <img className="app-menu-plugin-logo" src={page.logo} alt="" />
          : <PuzzleOutlined />,
      })),
    ],
  };
  // The rail and its settings share this model, so neither offers the demo's closed workspace.
  const staticGroups = isDemoMode()
    ? STATIC_NAV_GROUPS.map(group => ({ ...group, items: group.items.filter(entry => entry.key !== '/playground') }))
    : STATIC_NAV_GROUPS;
  const controlIndex = staticGroups.findIndex((group) => group.key === 'control');
  return [...staticGroups.slice(0, controlIndex), pluginGroup, ...staticGroups.slice(controlIndex)];
}
