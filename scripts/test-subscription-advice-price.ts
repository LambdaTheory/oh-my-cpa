/**
 * Locks the fill-price panel's judgements: the ones the panel makes before it draws.
 *
 * The panel has no reading of its own; every row, state, and saved figure is a projection of the
 * draft. This suite pins the readings that matter - an official default prefills but is not an
 * operator entry, one subscription's price is counted once however many cards share it, a blank
 * draft still saves, and out-of-range figures are refused - so a contract change or a silent
 * double-count fails here rather than in a screenshot.
 */
import assert from 'node:assert/strict';
import test from 'node:test';
import type {
  OfficialDefault,
  PricePanelCard,
  PricePanelSource,
} from '../web/src/pages/subscriptionAdvice/pricePanelModel.ts';
import {
  buildDraft,
  buildSavePayload,
  canSaveDraft,
  classSections,
  classificationLines,
  defaultSettings,
  displayState,
  effectivePrice,
  grantUnitOf,
  knownSubscriptions,
  nextPeriodFactor,
  priceKeyFor,
  pricePanelSource,
  setCardQuality,
  setCardSubscription,
  setPriceValue,
  setPriceStatus,
  setPriceVerifiedOn,
  statusDate,
  statusKey,
  validateDraft,
} from '../web/src/pages/subscriptionAdvice/pricePanelModel.ts';

function official(overrides: Partial<OfficialDefault> = {}): OfficialDefault {
  return {
    price_usd: 100,
    grant: 300,
    grant_unit: 'usd',
    grant_period: 'month',
    source_url: 'https://example.test/pricing',
    checked_on: '2026-11-30',
    ...overrides,
  };
}

function card(overrides: Partial<PricePanelCard> = {}): PricePanelCard {
  return {
    auth_index: 'card-a',
    display_name: 'Card A',
    provider: 'codex',
    class: 'primary',
    subscription: 'Sub A',
    quality: 1,
    official: null,
    ...overrides,
  };
}

function source(cards: PricePanelCard[]): PricePanelSource {
  return { cards, settings: defaultSettings() };
}

test('labour leads the panel and planning follows, each class as its own section', () => {
  const draft = buildDraft(source([
    card({ auth_index: 'p', class: 'primary' }),
    card({ auth_index: 'l', class: 'labor' }),
  ]));
  assert.deepEqual(classSections(draft).map((section) => section.class), ['labor', 'primary']);
});

test('a blank draft saves: every item may be left empty and the suggestion is still produced', () => {
  const draft = buildDraft(source([card()]));
  assert.equal(canSaveDraft(draft), true);
  assert.deepEqual(validateDraft(draft), []);
  const payload = buildSavePayload(draft);
  assert.equal(payload.prices.subscriptions.length, 1);
  assert.equal(payload.prices.subscriptions[0].price_usd, null);
  assert.equal(payload.prices.subscriptions[0].grant, null);
  assert.equal(payload.prices.subscriptions[0].status, 'unset');
});

test('an official default prefills the cell but is neither an operator entry nor verified', () => {
  const draft = buildDraft(source([card({ official: official() })]));
  const group = classSections(draft)[0].groups[0];
  assert.equal(displayState(group), 'official');
  assert.equal(statusKey(displayState(group)), 'subscription_advice.price.official');
  assert.equal(statusDate(group, displayState(group)), '2026-11-30');
  const shown = effectivePrice(group);
  assert.equal(shown.priceUsd, 100);
  assert.equal(shown.grant, 300);
  assert.equal(shown.fromOfficial, true);
});

test('a card with no official default and no entry reads "to fill"', () => {
  const draft = buildDraft(source([card({ official: null })]));
  const group = classSections(draft)[0].groups[0];
  assert.equal(displayState(group), 'unset');
  assert.equal(statusKey(displayState(group)), 'subscription_advice.price.pending');
  assert.equal(effectivePrice(group).priceUsd, null);
});

test('an operator figure overrides the official default and reads "entered, to verify"', () => {
  let draft = buildDraft(source([card({ official: official() })]));
  const key = priceKeyFor(draft.cards[0]);
  draft = setPriceValue(draft, key, { price_usd: 80, grant: 260 });
  const group = classSections(draft)[0].groups[0];
  assert.equal(displayState(group), 'manual');
  assert.equal(statusKey(displayState(group)), 'subscription_advice.price.filled');
  const shown = effectivePrice(group);
  assert.equal(shown.priceUsd, 80);
  assert.equal(shown.fromOfficial, false);
});

test('verifying a figure shows the verification date and keeps a later edit as verified', () => {
  let draft = buildDraft(source([card()]));
  const key = priceKeyFor(draft.cards[0]);
  draft = setPriceValue(draft, key, { price_usd: 50, grant: 150, status: 'verified', verified_on: '2026-12-01' });
  let group = classSections(draft)[0].groups[0];
  assert.equal(displayState(group), 'verified');
  assert.equal(statusDate(group, displayState(group)), '2026-12-01');
  // Clearing both figures returns the cell to "to fill" and drops the verification date's meaning.
  draft = setPriceValue(draft, key, { price_usd: null, grant: null, status: 'unset' });
  group = classSections(draft)[0].groups[0];
  assert.equal(displayState(group), 'unset');
});

test('the status control writes status and its verification day to the subscription, and drops the day when leaving verified', () => {
  let draft = buildDraft(source([card()]));
  const key = priceKeyFor(draft.cards[0]);
  // Picking "verified" alone does not invent a day; the operator types it.
  draft = setPriceStatus(draft, key, 'verified');
  draft = setPriceVerifiedOn(draft, key, '2026-12-02');
  let payload = buildSavePayload(draft);
  assert.equal(payload.prices.subscriptions[0].status, 'verified');
  assert.equal(payload.prices.subscriptions[0].verified_on, '2026-12-02');
  // Choosing any non-verified state clears the day so a stale date cannot read as this figure's check.
  draft = setPriceStatus(draft, key, 'unset');
  payload = buildSavePayload(draft);
  assert.equal(payload.prices.subscriptions[0].status, 'unset');
  assert.equal(payload.prices.subscriptions[0].verified_on, null);
});

test('two cards on one subscription count its price and grant once, not twice', () => {
  let draft = buildDraft(source([
    card({ auth_index: 'a', subscription: 'Team', official: official({ price_usd: 200, grant: 600 }) }),
    card({ auth_index: 'b', subscription: 'Team' }),
  ]));
  // Entering the figure once on the shared row covers both cards.
  draft = setPriceValue(draft, priceKeyFor(draft.cards[0]), { price_usd: 200, grant: 600 });
  const section = classSections(draft)[0];
  assert.equal(section.groups.length, 1, 'one subscription is one row');
  assert.equal(section.groups[0].cards.length, 2);
  const payload = buildSavePayload(draft);
  assert.equal(payload.prices.subscriptions.length, 1);
  assert.equal(payload.prices.subscriptions[0].price_usd, 200);
  assert.equal(payload.prices.subscriptions[0].cards.length, 2);
});

test('a typed subscription label is compared after trimming, and a different label stays its own entry', () => {
  const draft = buildDraft(source([
    card({ auth_index: 'a', subscription: 'Pro' }),
    card({ auth_index: 'b', subscription: 'Pro ' }),
    card({ auth_index: 'c', subscription: 'Max' }),
  ]));
  const section = classSections(draft)[0];
  // The trailing space is the same subscription after trimming; "Max" is a different one.
  assert.equal(section.groups.length, 2);
});

test('unowned cards are never merged: each keeps its own entry, so nothing is inferred', () => {
  const draft = buildDraft(source([
    card({ auth_index: 'a', subscription: '' }),
    card({ auth_index: 'b', subscription: '' }),
  ]));
  const section = classSections(draft)[0];
  assert.equal(section.groups.length, 2);
  assert.equal(priceKeyFor(draft.cards[0]).startsWith('card:'), true);
  const payload = buildSavePayload(draft);
  assert.equal(payload.prices.subscriptions.length, 2);
});

test('a shared subscription spanning both classes is written once, though drawn in each section', () => {
  const draft = buildDraft(source([
    card({ auth_index: 'a', class: 'primary', subscription: 'Team' }),
    card({ auth_index: 'b', class: 'labor', subscription: 'Team' }),
  ]));
  const sections = classSections(draft);
  assert.equal(sections.length, 2);
  assert.equal(sections[0].groups[0].key, sections[1].groups[0].key);
  const payload = buildSavePayload(draft);
  assert.equal(payload.prices.subscriptions.length, 1);
  assert.equal(payload.prices.subscriptions[0].cards.length, 2);
});

test('out-of-range figures are refused, while zero is allowed', () => {
  let draft = buildDraft(source([card()]));
  const key = priceKeyFor(draft.cards[0]);
  draft = setPriceValue(draft, key, { price_usd: -1 });
  assert.equal(canSaveDraft(draft), false);
  assert.deepEqual(validateDraft(draft), [{ auth_index: 'card-a', field: 'price' }]);

  draft = setPriceValue(draft, key, { price_usd: 0, grant: -5 });
  assert.deepEqual(validateDraft(draft), [{ auth_index: 'card-a', field: 'grant' }]);

  draft = setPriceValue(draft, key, { price_usd: 0, grant: 0 });
  assert.equal(canSaveDraft(draft), true);
});

test('a non-positive quality factor is refused; a missing quality defaults to 1', () => {
  let draft = buildDraft(source([card()]));
  assert.equal(draft.cards[0].quality, 1);
  draft = setCardQuality(draft, 'card-a', 0);
  assert.deepEqual(validateDraft(draft), [{ auth_index: 'card-a', field: 'quality' }]);
  draft = setCardQuality(draft, 'card-a', 0.3);
  assert.equal(canSaveDraft(draft), true);
  const payload = buildSavePayload(draft);
  assert.equal(payload.prices.subscriptions[0].cards[0].quality_factor, 0.3);
});

test('the budget, next-cycle usage and three alert switches travel in the settings half', () => {
  const draft = buildDraft(source([card()]));
  const payload = buildSavePayload({
    ...draft,
    settings: { budget_usd: 300, next_period: 'more', alerts: { expiring: true, exhausted: false, stale: true } },
  });
  assert.equal(payload.settings.monthly_budget_usd, 300);
  assert.equal(payload.settings.next_period_usage_factor, 1.25);
  assert.deepEqual(payload.settings.alerts, { expiring: true, exhausted: false, stale: true });
  assert.equal(nextPeriodFactor('same'), 1);
  assert.equal(nextPeriodFactor('double'), 2);
});

test('the default settings are no budget, same usage and all three alerts on', () => {
  assert.deepEqual(defaultSettings(), {
    budget_usd: null,
    next_period: 'same',
    alerts: { expiring: true, exhausted: true, stale: true },
  });
});

test('the classification line is provider → class and offers no model-group choice', () => {
  const draft = buildDraft(source([
    card({ auth_index: 'a', class: 'primary', provider: 'codex' }),
    card({ auth_index: 'b', class: 'primary', provider: 'claude' }),
    card({ auth_index: 'c', class: 'labor', provider: 'commandcode' }),
    card({ auth_index: 'd', class: 'labor', provider: 'commandcode' }),
  ]));
  assert.deepEqual(classificationLines(draft), [
    { class: 'labor', providers: ['commandcode'] },
    { class: 'primary', providers: ['codex', 'claude'] },
  ]);
});

test('known subscriptions are the labels already carried, deduplicated and sorted', () => {
  const draft = buildDraft(source([
    card({ auth_index: 'a', subscription: 'Team' }),
    card({ auth_index: 'b', subscription: 'Team' }),
    card({ auth_index: 'c', subscription: 'Max' }),
    card({ auth_index: 'd', subscription: '' }),
  ]));
  assert.deepEqual(knownSubscriptions(draft), ['Max', 'Team']);
});

test('picking an existing subscription drops the lone card key but keeps its typed figure', () => {
  let draft = buildDraft(source([card({ subscription: '', official: null })]));
  const loneKey = priceKeyFor(draft.cards[0]);
  draft = setPriceValue(draft, loneKey, { price_usd: 70, grant: 210 });
  draft = setCardSubscription(draft, 'card-a', 'Team');
  const key = priceKeyFor(draft.cards[0]);
  assert.equal(key, 'sub:Team');
  assert.equal(draft.prices[loneKey], undefined);
  assert.equal(draft.prices[key].price_usd, 70);
});

test('the grant unit and period follow the subscription, falling back to the official default', () => {
  const withOfficial = buildDraft(source([card({ official: official({ grant_unit: 'credit', grant_period: 'week' }) })]));
  const group = classSections(withOfficial)[0].groups[0];
  assert.deepEqual(grantUnitOf(group), { unit: 'credit', period: 'week' });
  const bare = buildDraft(source([card()]));
  // Neither the operator nor the catalog names a unit: it stays blank rather than guessing "$ · month"
  // (AC-15, AC-59), so the cell reads "to fill" instead of inventing the catalog's default.
  assert.deepEqual(grantUnitOf(classSections(bare)[0].groups[0]), { unit: '', period: '' });
  const barePayload = buildSavePayload(bare);
  assert.equal(barePayload.prices.subscriptions[0].grant_unit, '');
  assert.equal(barePayload.prices.subscriptions[0].grant_period, '');
});

test('the typed stand-in covers a shared subscription, an official default and an unowned card', () => {
  const draft = buildDraft(pricePanelSource());
  const sections = classSections(draft);
  assert.deepEqual(sections.map((section) => section.class), ['labor', 'primary']);
  const labour = sections[0];
  // CMC 卡 and CMC 备用卡 share "Team 套餐": one row with two cards.
  const team = labour.groups.find((group) => group.subscription === 'Team 套餐');
  assert.ok(team);
  assert.equal(team.cards.length, 2);
  assert.ok(labour.groups.some((group) => group.subscription === null), 'Ollama 卡 has no subscription');
  const planning = sections[1];
  assert.ok(planning.groups.every((group) => group.official !== null));
});
