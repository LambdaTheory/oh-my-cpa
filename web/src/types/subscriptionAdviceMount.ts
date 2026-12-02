/**
 * Where the subscription advice page is mounted.
 *
 * The address, the menu label and the back label live here rather than at each call site, so the
 * route table, the navigation entry, the page header and the browser check all name one definition.
 * A navigation redesign can move the entry to another group without touching the page.
 */
export const SUBSCRIPTION_ADVICE_PATH = '/subscription-advice';

/** The copy key for the page's menu label and its title. */
export const SUBSCRIPTION_ADVICE_NAV_LABEL_KEY = 'nav.subscription_advice';

/** The back control's label; the control itself moves through browser history. */
export const SUBSCRIPTION_ADVICE_BACK_LABEL_KEY = 'common.back';
