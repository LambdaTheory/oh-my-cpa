/**
 * Browser claims for the managed-lending surfaces.
 *
 * The four state bars, the settings group and the OAuth entry each need an engine: the claim is
 * about what a reader actually sees (both pools of a provider agreeing, buttons that exist only in
 * some states, a row that folds on a phone) rather than about the value a reducer returned. The
 * settings group and the entry are reachable today; the pool bars arrive with the page mount and
 * their scenarios are registered with it.
 */
import { until, settleLayout, measureStable } from '../harness.mjs';
import { createManagedClock, managedFixtures } from './fixtures.mjs';

const STATE_LABEL = {
  running: 'Managed',
  idle: 'Managed · standing by',
  paused: 'Paused',
  failed: 'Paused · error',
};

async function openLending(page, base) {
  await page.goto(`${base}/quota-lending`, { waitUntil: 'domcontentloaded' });
  await page.locator('[data-lending-view="page"]').waitFor({ state: 'visible', timeout: 20_000 });
}

function stateBars(page, state) {
  return page.locator(`[data-lending-managed-bar="${state}"]`);
}

/** One managed state, with every pool of the provider saying the same thing. */
export function managedStateScenario(state) {
  const clock = createManagedClock(state);
  const run = async ({ base, page, check }) => {
    await openLending(page, base);
    const bars = stateBars(page, state);
    await until(async () => (await bars.count()) === 2, { label: `two pools to show the ${state} bar` });
    check(
      `${state}: every pool of one provider shows the same state`,
      (await bars.count()) === 2
        && (await page.locator('[data-lending-managed-bar]').count()) === 2,
    );
    check(
      `${state}: the state is stated in words`,
      (await page.locator(`[data-lending-managed-state-label="${state}"]`).count()) === 2
        && (await page.locator('[data-lending-managed-state-label]').first().innerText()).trim() === STATE_LABEL[state],
    );

    const bar = bars.first();
    const text = await bar.innerText();
    if (state === 'running') {
      check('running: the bar names the last adjustment and the next earliest instant',
        /Last:/.test(text) && /No earlier than/.test(text), text);
      check('running: the bar offers records, pause and leave',
        (await bar.getByRole('button', { name: 'Records' }).count()) === 1
          && (await bar.getByRole('button', { name: 'Pause' }).count()) === 1
          && (await bar.getByRole('button', { name: 'Leave managed mode' }).count()) === 1);
      await bar.getByRole('button', { name: 'Records' }).click();
      const rows = page.locator('[data-lending-managed-record]');
      // F-8: an undo is a write, so the log carries its own row beside the change it undid. The
      // count is therefore open-ended; what matters is that the undo reaches the page.
      await until(async () => (await rows.count()) >= 3, { label: 'the adjustment records to load' });
      const first = (await rows.first().innerText()).replace(/\s+/g, ' ');
      check('the newest adjustment is read first, with its source, move and reason',
        /automatic/i.test(first) && first.includes('10 → -10') && first.includes('Applied')
          && first.includes('The recommended order changed'), first);
      const uncertain = rows.filter({ hasText: 'Result uncertain' });
      const undone = rows.filter({ hasText: 'credential-04' });
      const undoneText = (await undone.count()) === 1
        ? (await undone.first().innerText()).replace(/\s+/g, ' ')
        : '';
      check('the log lists writes only, and a timed-out write reads as uncertain',
        (await uncertain.count()) === 1
          && (await uncertain.first().getAttribute('data-lending-managed-record')) === '3'
          && /credential-03/.test(await uncertain.first().innerText()));
      check('the log carries the undo as its own row beside the change it undid',
        (await rows.count()) >= 3
          && (await undone.count()) === 1
          && undoneText.includes('10 → 0')
          && undoneText.includes('Applied'));
      check('the log links to the operation audit',
        (await bar.getByRole('link', { name: 'See everything in the operation audit' }).getAttribute('href') ?? '').endsWith('/audit'));
      await bar.getByRole('button', { name: 'Pause' }).click();
      await until(() => clock.writes.includes('pause'), { label: 'the pause request' });
      check('pausing is one request for the provider', clock.writes.filter((entry) => entry === 'pause').length === 1);
      clock.managedOverrides = { last_adjustment: null };
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.locator('[data-lending-view="page"]').waitFor({ state: 'visible', timeout: 20_000 });
      const withoutLast = await stateBars(page, 'running').first().innerText();
      check('running without an adjustment omits that item but keeps the next instant',
        !/Last:/.test(withoutLast) && /No earlier than/.test(withoutLast), withoutLast);
      clock.managedOverrides = {};
    } else if (state === 'idle') {
      // Standing by only happens when every pool has no advice (contract 5.1), so the bar sits on the
      // no-advice surface; its presence there is the fix for the surface that used to be missing.
      check('idle: the bar sits on the no-advice surface of every pool',
        (await page.locator('[data-lending-state="no_advice"]').count()) === 2, text);
      check('idle: the bar says there is no usable advice', /No usable advice right now/.test(text), text);
      check('idle: pausing, records and leaving are all reachable',
        (await bar.getByRole('button', { name: 'Pause' }).count()) === 1
          && (await bar.getByRole('button', { name: 'Records' }).count()) === 1
          && (await bar.getByRole('button', { name: 'Leave managed mode' }).count()) === 1);
    } else if (state === 'paused') {
      check('paused: both possible causes of a manual change are stated, with the two numbers',
        /codex-b\.json is now 10, not the 20 OMC last set/.test(text)
          && /changed by hand, or CPA restarted and restored the old value/i.test(text), text);
      check('paused: resume and leave are both available',
        await bar.getByRole('button', { name: 'Resume' }).isEnabled()
          && await bar.getByRole('button', { name: 'Leave managed mode' }).isEnabled());
      await bar.getByRole('button', { name: 'Resume' }).click();
      await until(() => clock.writes.includes('resume'), { label: 'the resume request' });
      clock.managedOverrides = {
        reason_code: 'daily_limit',
        reason_values: { card_name: 'codex-b.json', daily_count: 3 },
      };
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.locator('[data-lending-managed-bar="paused"]').first().waitFor({ timeout: 20_000 });
      const daily = await page.locator('[data-lending-managed-bar="paused"]').first().innerText();
      check('paused at the daily limit names the card and how many times today',
        /codex-b\.json was adjusted 3 times today, which is the limit; adjust it again tomorrow/.test(daily), daily);
      clock.managedOverrides = { reason_code: 'restart_unverified' };
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.locator('[data-lending-managed-bar="paused"]').first().waitFor({ timeout: 20_000 });
      const restarted = await page.locator('[data-lending-managed-bar="paused"]').first().innerText();
      check('a batch interrupted by a restart asks for a check before continuing',
        /The last write stopped partway; check the credential detail before continuing/.test(restarted), restarted);
      clock.managedOverrides = {};
    } else {
      check('failed: the bar names the card that still reads the old number',
        /codex-a\.json did not take the new number and still reads the old one/.test(text), text);
      check('failed: retry and leave are offered, resume is not',
        (await bar.getByRole('button', { name: 'Retry' }).count()) === 1
          && (await bar.getByRole('button', { name: 'Resume' }).count()) === 0
          && (await bar.getByRole('button', { name: 'Leave managed mode' }).count()) === 1);
      await bar.getByRole('button', { name: 'Retry' }).click();
      await until(() => clock.writes.includes('resume'), { label: 'the retry request' });
      clock.managedOverrides = {
        reason_code: 'write_failed',
        reason_values: { card_name: 'codex-a.json', error_code: 'unknown' },
      };
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.locator('[data-lending-managed-bar="failed"]').first().waitFor({ timeout: 20_000 });
      const uncertain = await page.locator('[data-lending-managed-bar="failed"]').first().innerText();
      check('an unreadable outcome is never worded as a failed write',
        /Could not read the current number of codex-a\.json/.test(uncertain)
          && /Retried once automatically/.test(uncertain)
          && !/did not take the new number/.test(uncertain), uncertain);
      clock.managedOverrides = {};
    }

    // Leaving is confirmed, and the confirmation can be closed from the keyboard.
    await bar.getByRole('button', { name: 'Leave managed mode' }).click();
    const dialog = page.locator('.ant-modal:visible').filter({ hasText: 'Leave managed mode for codex?' });
    await dialog.waitFor({ timeout: 10_000 });
    check('leaving explains that the numbers already set stay as they are',
      /no longer adjusts automatically/.test(await dialog.innerText())
        && /stay as they are/.test(await dialog.innerText()));
    await page.keyboard.press('Escape');
    await until(async () => (await page.locator('.ant-modal:visible').count()) === 0, { label: 'Escape to close the confirmation' });
    await settleLayout(page);
  };
  return { clock, run };
}

/**
 * The OAuth entry: a two-state label, a light marker when a provider is managed, and no block.
 */
export function managedEntryScenario() {
  const clock = createManagedClock('running');
  clock.poolCount = 1;
  const run = async ({ base, page, check }) => {
    const gotoEntry = async () => {
      await page.goto(`${base}/oauth-management`, { waitUntil: 'domcontentloaded' });
      await page.locator('.terminal-page-head').first().waitFor({ timeout: 20_000 });
      await page.locator('[data-lending-entry]').waitFor({ timeout: 20_000 });
    };
    await gotoEntry();
    const entry = page.locator('[data-lending-entry]');
    const entryText = async () => (await entry.innerText()).replace(/\s+/g, ' ').trim();
    check('the entry names the count and the managed marker',
      (await entryText()) === 'Quota lending · 1 to change · Managed'
        && (await entry.getAttribute('data-lending-entry-managed')) === 'running',
      await entryText());
    const inline = await entry.evaluate((node) => ({
      inHead: node.closest('.terminal-page-head') !== null,
      height: node.getBoundingClientRect().height,
    }));
    check('the marker stays inline in the page header', inline.inHead && inline.height <= 28, JSON.stringify(inline));

    clock.state = 'paused';
    await gotoEntry();
    check('a halted provider turns the marker orange and says so in words',
      (await entryText()) === 'Quota lending · 1 to change · Management paused'
        && (await entry.getAttribute('data-lending-entry-managed')) === 'paused',
      await entryText());

    clock.state = 'not_managed';
    await gotoEntry();
    check('nothing managed adds no marker',
      (await entry.getAttribute('data-lending-entry-managed')) === null
        && !(await entry.innerText()).includes('Managed'), await entry.innerText());

    clock.state = 'running';
    clock.lendingMode = 'null';
    await page.goto(`${base}/oauth-management`, { waitUntil: 'domcontentloaded' });
    await page.locator('.terminal-page-head').first().waitFor({ timeout: 20_000 });
    check('a missing lending body leaves no entry and no bar',
      (await page.locator('[data-lending-entry]').count()) === 0
        && (await page.locator('[data-lending-managed-bar]').count()) === 0);
    await page.goto(`${base}/quota-lending`, { waitUntil: 'domcontentloaded' });
    await page.locator('[data-lending-view="page"]').waitFor({ state: 'visible', timeout: 20_000 });
    check('the emergency stop survives a missing lending body',
      (await page.locator('[data-lending-managed-pause-all]').count()) === 1);
  };
  return { clock, run };
}

/** The settings group: the two controls, their writes, and the deployment force-off. */
export function managedSettingsScenario() {
  const clock = createManagedClock('not_managed');
  const run = async ({ base, page, check }) => {
    await page.goto(`${base}/omc-settings`, { waitUntil: 'domcontentloaded' });
    await page.locator('.omc-settings-page').waitFor({ state: 'visible', timeout: 20_000 });
    const row = page.locator('.settings-toggle-row').filter({ hasText: 'Apply recommendations and managed mode' });
    await row.waitFor({ timeout: 10_000 });
    const toggle = row.getByRole('switch', { name: 'Apply recommendations and managed mode' });
    await until(() => toggle.isEnabled(), { label: 'the switch to finish loading' });
    check('the switch starts off and explains exactly what it changes',
      (await toggle.getAttribute('aria-checked')) === 'false'
        && (await row.innerText()).includes("Turns on the two buttons on the quota lending page; changes only each credential's priority."),
      await row.innerText());
    check('every adjustment is the default notification level',
      await page.getByRole('radio', { name: 'Every adjustment' }).isChecked());

    await toggle.click();
    await until(() => clock.saveBodies.length === 1, { label: 'the switch write' });
    check('turning it on writes the switch and leaves the level alone',
      JSON.stringify(clock.saveBodies[0]) === JSON.stringify({ enabled: true, notification_level: 'all' }),
      JSON.stringify(clock.saveBodies[0]));
    // The switch flips once the saved value is re-read, which under load happens a frame or two
    // after the write; poll the rendered state instead of sampling it immediately (F-15).
    await until(async () => (await toggle.getAttribute('aria-checked')) === 'true', { label: 'the switch to read back on' });
    check('the switch reads back the saved web value', (await toggle.getAttribute('aria-checked')) === 'true');

    const notificationRow = page.locator('.settings-toggle-row').filter({ hasText: 'Feishu notifications for managed mode' });
    await notificationRow.locator('.ant-segmented-item').filter({ hasText: 'Only pauses and errors' }).click();
    await until(() => clock.saveBodies.length === 2, { label: 'the notification write' });
    check('changing the level writes it and keeps the switch on',
      JSON.stringify(clock.saveBodies[1]) === JSON.stringify({ enabled: true, notification_level: 'pause_failure' }),
      JSON.stringify(clock.saveBodies[1]));

    clock.settings = { ...clock.settings, enabled_source: 'env_force_off' };
    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.locator('.omc-settings-page').waitFor({ state: 'visible', timeout: 20_000 });
    const forced = page.locator('.settings-toggle-row').filter({ hasText: 'Apply recommendations and managed mode' });
    await until(async () => (await forced.innerText()).includes('Disabled by deployment settings'), { label: 'the deployment force-off to be named' });
    const forcedLevel = page.locator('.settings-toggle-row').filter({ hasText: 'Feishu notifications for managed mode' });
    check('a deployment force-off greys out both rows and says why on each',
      await forced.getByRole('switch').isDisabled()
        && (await forced.innerText()).includes('Disabled by deployment settings')
        && await forcedLevel.locator('input[type="radio"]').first().isDisabled()
        && (await forcedLevel.innerText()).includes('Disabled by deployment settings'));

    clock.settings = { ...clock.settings, enabled: true, enabled_source: 'env_force_on', web_enabled: false };
    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.locator('.omc-settings-page').waitFor({ state: 'visible', timeout: 20_000 });
    const forcedOn = page.locator('.settings-toggle-row').filter({ hasText: 'Apply recommendations and managed mode' });
    await until(async () => (await forcedOn.innerText()).includes('Enabled by deployment settings'), { label: 'the deployment force-on to be named' });
    const forcedOnLevel = page.locator('.settings-toggle-row').filter({ hasText: 'Feishu notifications for managed mode' });
    check('a deployment force-on greys out only the switch, and the level stays editable',
      await forcedOn.getByRole('switch').isDisabled()
        && (await forcedOn.innerText()).includes('Enabled by deployment settings')
        && !(await forcedOnLevel.locator('input[type="radio"]').first().isDisabled()));
  };
  return { clock, run };
}

/**
 * Phone width: no page-level horizontal scroll, the bar's controls stay inside the column, the
 * records stack, and the leave confirmation fills the screen with its buttons at the bottom.
 */
export function managedNarrowScenario() {
  const clock = createManagedClock('running');
  clock.poolCount = 1;
  const run = async ({ base, page, check }) => {
    await openLending(page, base);
    await page.locator('[data-lending-managed-bar="running"]').waitFor({ timeout: 20_000 });
    await settleLayout(page);
    const overflow = await page.evaluate(() => ({
      scroll: document.documentElement.scrollWidth,
      client: document.documentElement.clientWidth,
    }));
    check('the page does not scroll sideways', overflow.scroll <= overflow.client + 1, JSON.stringify(overflow));
    const insideColumn = await page.locator('[data-lending-managed-bar="running"]').first().evaluate((bar) => {
      const box = bar.getBoundingClientRect();
      return [...bar.querySelectorAll('button')].every((button) => {
        const rect = button.getBoundingClientRect();
        return rect.right <= box.right + 1 && rect.left >= box.left - 1;
      });
    });
    check('every status-bar control stays inside the column', insideColumn);

    await page.getByRole('button', { name: 'Leave managed mode' }).click();
    const dialog = page.locator('.ant-modal:visible');
    await dialog.waitFor({ timeout: 10_000 });
    const width = await measureStable(
      () => dialog.evaluate((node) => node.getBoundingClientRect().width),
      { page, label: 'the leave confirmation width' },
    );
    const viewport = await page.evaluate(() => window.innerWidth);
    // antd keeps an 8px gutter on each side of a 100%-wide dialog, so "the phone width" is the
    // viewport minus that gutter, not the raw viewport.
    check('the confirmation takes the phone width', width >= viewport - 20, `${width} of ${viewport}`);
    const buttons = page.locator('.ant-modal:visible .ant-btn-block');
    check('both confirmation buttons span the dialog', (await buttons.count()) === 2);
    await page.getByRole('button', { name: /Cancel/ }).click();
    await until(async () => (await page.locator('.ant-modal:visible').count()) === 0, { label: 'the confirmation to close' });

    await page.getByRole('button', { name: 'Records' }).click();
    const rows = page.locator('[data-lending-managed-record]');
    await until(async () => (await rows.count()) >= 1, { label: 'the records to load' });
    const stacked = await rows.first().evaluate((row) => {
      const tops = [...row.children].map((child) => Math.round(child.getBoundingClientRect().top));
      return tops.length === 3 && tops[0] < tops[1] && tops[1] < tops[2];
    });
    check('each record folds into three stacked lines', stacked);
  };
  return { clock, run };
}

export { managedFixtures };
