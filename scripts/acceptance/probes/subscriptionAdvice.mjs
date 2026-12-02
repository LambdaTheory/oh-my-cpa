/**
 * The subscription-advice page reads the four real endpoints.
 *
 * The page used to draw a module-level preview unconditionally - the same
 * stand-in figures on every deployment - so a probe that only asserted "the grid
 * renders" would have passed against a page that never called the backend. What
 * this scenario proves instead is that the numbers on the screen come from the
 * response: the main read is served a coverage count the preview does not carry
 * (the preview writes 42), and the page must paint that count and the classes
 * the read named, not the preview's.
 *
 * The router is what makes the difference observable. It records each read the
 * page makes and answers with a body shaped like the handler's own, so a page
 * that ignores the endpoint leaves the coverage note blank or at the preview's
 * figure, and the check fails.
 */
const COVERAGE = 7;
const WINDOW_DAYS = 7;

/** One class block the page can draw without any of the later panels. */
function classBlock(cls, state) {
  return {
    class: cls,
    providers: cls === 'primary' ? ['codex', 'claude'] : ['antigravity'],
    card_count: cls === 'primary' ? 2 : 1,
    state,
    closed: state === 'enough',
    readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: false, count: 0, days: 0 } },
    coverage: [],
    topped: { measured: { n: 2, m: 0 }, estimated: { n: 0, m: 0 } },
    suggestion: null,
    downgrade: { reasons: [] },
    evidence: {
      cycles: [],
      capacity: [],
      demand: { need_weighted: null, held_weighted: null, borrowed: null, gap: null, missing_models: false },
      economics: [],
      tps: [],
      underused: [],
      updated_at_ms: null,
      valid_until_ms: null,
    },
  };
}

function adviceBody(now) {
  return {
    generated_at_ms: now,
    coverage_days: COVERAGE,
    window_days: WINDOW_DAYS,
    classes: [classBlock('primary', 'enough'), classBlock('labor', 'direction')],
    unclassified: { providers: [], card_count: 0 },
    not_in_advice: [],
    alerts: [],
    settings_summary: { budget_usd: null, next_period: 'same', alerts: { expiring: true, exhausted: true, stale: true } },
  };
}

function vacuumBody(now) {
  return {
    generated_at_ms: now,
    window_days: WINDOW_DAYS,
    today_ms: Math.floor(now / 86_400_000) * 86_400_000,
    classes: [
      {
        class: 'primary',
        card_count: 2,
        lanes: [
          { auth_index: 'card-a', state: 'stale', segments: [] },
          { auth_index: 'card-b', state: 'stale', segments: [] },
        ],
        usable: [],
        gaps: [],
        labor_covers: [],
        actions: [],
      },
      {
        class: 'labor',
        card_count: 1,
        lanes: [{ auth_index: 'card-c', state: 'stale', segments: [] }],
        usable: [],
        gaps: [],
        labor_covers: [],
        actions: [],
      },
    ],
  };
}

export async function subscriptionAdviceReads({ base, page, check }) {
  const reads = [];
  const now = Date.now();

  await page.route('**/omc/api/**/management/subscription-advice**', async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    reads.push(path);
    if (path.endsWith('/vacuum')) return route.fulfill({ json: vacuumBody(now) });
    if (path.endsWith('/summary')) return route.fulfill({ json: { needs_topup_classes: 1, unreadable: false } });
    if (path.endsWith('/catalog')) return route.fulfill({ json: { generated_at_ms: now, entries: [] } });
    return route.fulfill({ json: adviceBody(now) });
  });

  // Reach the page through the rail, so the navigation entry is proven as well.
  await page.goto(base + '/dashboard', { waitUntil: 'domcontentloaded' });
  const entry = page.locator('.app-menu [data-route-path="/subscription-advice"]');
  await entry.waitFor({ timeout: 20_000 });
  await entry.click();

  const pageRoot = page.locator('[data-subscription-advice="page"]');
  await pageRoot.waitFor({ timeout: 20_000 });
  // The first visit downloads the page's lazily split chunk before it can read
  // anything, so this waits on the grid itself rather than sampling it once.
  await page.locator('[data-subscription-advice-grid="true"]').waitFor({ timeout: 20_000 });

  check('the page read the main endpoint', reads.some((path) => path.endsWith('/management/subscription-advice')));
  check('the page read the vacuum endpoint', reads.some((path) => path.endsWith('/vacuum')));

  // The coverage note is the direct evidence: it shows the served count, and the
  // preview's fixed 42 would mean the endpoint was ignored.
  // The coverage note sits in the page header's subtitle inside the page root, so
  // read the whole page text rather than guessing a header selector.
  const header = await pageRoot.innerText().catch(() => '');
  check(
    'the coverage note shows the served day count, not the preview',
    header.includes(String(COVERAGE)) && !header.includes('42'),
    `header text: ${header.replace(/\s+/g, ' ').slice(0, 120)}`,
  );

  // Both class cells come from the served bodies, each carrying the state it was
  // given.
  const states = await page.locator('[data-advice-class]').evaluateAll(
    (nodes) => nodes.map((node) => [node.getAttribute('data-advice-class'), node.getAttribute('data-advice-state')]),
  );
  check(
    'both classes draw the state the response named',
    states.some(([cls, state]) => cls === 'primary' && state === 'enough')
      && states.some(([cls, state]) => cls === 'labor' && state === 'direction'),
    JSON.stringify(states),
  );

  // The vacuum timeline exists under the cells.
  check('the vacuum timeline renders', await page.locator('[data-vacuum="board"]').count() > 0);
  check(
    'the page did not fall back to the labelled preview',
    await page.locator('[data-subscription-advice-preview="true"]').count() === 0,
  );
}
