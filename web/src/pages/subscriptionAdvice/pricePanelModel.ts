/**
 * The fill-price panel, as data.
 *
 * Every judgement the panel makes - which rows share one subscription, whether a cell shows an
 * operator's value or the catalog's official default, what the save writes, and what is out of
 * range - lives here rather than in `PricePanel.tsx`. Node runs `scripts/test-*.ts` through
 * `--experimental-strip-types`, which cannot load a `.tsx` module, so a judgement written in the
 * component could not be covered. The same split already keeps `gridModel.ts` apart from the grid.
 *
 * Two rules shape the shapes below:
 *
 * - **A price belongs to a subscription, not a card.** Cards sharing one subscription share one
 *   price and one grant, written once and never multiplied by the number of cards (AC-60, 5.16).
 *   An ownership unknown (an empty subscription) is its own entry: two unowned cards are never
 *   silently merged, because nothing here may decide they are one subscription (AC-60).
 * - **An official default is not an operator entry.** A catalog price prefills the control and is
 *   labelled "official · checked {date}"; it neither counts as entered nor as verified (AC-15).
 *
 * This module imports only the frozen DTO's types. When P8/P10 land, `PricePanelSource` is what the
 * real read supplies; until then `pricePanelSource()` is the typed stand-in and every field stays
 * checked against the contract.
 */
import type { AdviceClass } from '../../types/subscriptionAdvice';

/** How far the operator has confirmed a price. The official default is not one of these (AC-15). */
export type PriceStatus = 'unset' | 'manual' | 'verified';

/**
 * What a price cell shows. `official` is a fourth display state that only the catalog produces; it
 * is deliberately outside `PriceStatus`, because it is not something the operator entered.
 */
export type PriceDisplayState = 'unset' | 'official' | 'manual' | 'verified';

/** The catalog's official default for a card's type (provider + plan), with its source (AC-15). */
export interface OfficialDefault {
  price_usd: number | null;
  grant: number | null;
  grant_unit: string;
  grant_period: string;
  /** The vendor page the operator can check the figure against; empty when none was recorded. */
  source_url: string;
  /** The day the figure was checked, `YYYY-MM-DD`; empty when the cell was never filled. */
  checked_on: string;
}

/** One subscription's price and grant, as the operator left them. */
export interface PriceValue {
  price_usd: number | null;
  grant: number | null;
  grant_unit: string;
  grant_period: string;
  status: PriceStatus;
  /** The day the operator verified the figure, `YYYY-MM-DD`; null until verified. */
  verified_on: string | null;
}

/** One card in the panel: what it is called, where it belongs, and its quality (AC-27, AC-48). */
export interface PricePanelCard {
  auth_index: string;
  /** The card's name in the OAuth workspace; the only identifier the panel may show (AC-27). */
  display_name: string;
  provider: string;
  class: AdviceClass;
  /** The subscription this card belongs to; empty means ownership is unknown (AC-60). */
  subscription: string;
  /** The operator's subjective quality, defaulting to 1 (AC-48, AC-61). */
  quality: number;
  /** The official default for this card's type, or null when the catalog has none. */
  official: OfficialDefault | null;
}

/** The panel's global settings: budget, next-cycle usage, and the three alert switches (AC-48). */
export interface SettingsDraft {
  budget_usd: number | null;
  next_period: 'same' | 'more' | 'double';
  alerts: { expiring: boolean; exhausted: boolean; stale: boolean };
}

/** The whole editable panel: the cards, the prices keyed by subscription, and the settings. */
export interface PricePanelDraft {
  cards: PricePanelCard[];
  /** Keyed by `priceKeyFor(card)`; one entry per subscription, or per unowned card. */
  prices: Record<string, PriceValue>;
  settings: SettingsDraft;
}

/** What P8/P10 supply to build a draft: the cards and the settings already stored. */
export interface PricePanelSource {
  cards: PricePanelCard[];
  settings: SettingsDraft;
}

/** One subscription's editor: its price/grant and the cards that share it (AC-60). */
export interface PriceGroup {
  key: string;
  subscription: string | null;
  cards: PricePanelCard[];
  official: OfficialDefault | null;
  value: PriceValue;
}

/** One class's section of the panel, with its read-only provider line (AC-42). */
export interface ClassSection {
  class: AdviceClass;
  providers: string[];
  groups: PriceGroup[];
}

/** A card with a per-field problem; the panel disables Save while any exists. */
export interface ValidationIssue {
  auth_index: string;
  field: 'price' | 'grant' | 'quality' | 'budget';
}

/** The settings half of the save, mirroring the Go `Settings` (impl-plan §2.1). */
export interface SettingsPutRequest {
  monthly_budget_usd: number | null;
  next_period_usage_factor: number;
  alerts: { expiring: boolean; exhausted: boolean; stale: boolean };
}

/** One subscription as the write carries it: price and grant once, quality per card (AC-48). */
export interface SubscriptionWrite {
  /** The subscription's identifier; a lone unowned card carries its own derived key. */
  subscription_id: string;
  label: string;
  price_usd: number | null;
  grant: number | null;
  grant_unit: string;
  grant_period: string;
  status: PriceStatus;
  verified_on: string | null;
  /** The cards that share this subscription, each with its own quality factor. */
  cards: Array<{ auth_index: string; quality_factor: number }>;
}

/** The prices half of the save (impl-plan §2.2 `PUT .../prices`). */
export interface PricesPutRequest {
  subscriptions: SubscriptionWrite[];
}

/** Everything one Save writes: the settings and the prices, each subscription once. */
export interface PriceSavePayload {
  settings: SettingsPutRequest;
  prices: PricesPutRequest;
}

/** Labour leads the panel, planning follows (5.5 lists the cards 力工 first). */
export const PANEL_CLASS_ORDER: readonly AdviceClass[] = ['labor', 'primary'];

/** The quality factor is a positive ratio; 1 is the neutral default (AC-48). */
export const DEFAULT_QUALITY_FACTOR = 1;

export function emptyPriceValue(): PriceValue {
  return {
    price_usd: null,
    grant: null,
    // Empty, not "usd/month": an untouched cell has no operator unit, so the cell and the write
    // fall back to the catalog's official unit and period (AC-15). A hard-coded default here would
    // make an official "credit / week" default read as "usd / month".
    grant_unit: '',
    grant_period: '',
    status: 'unset',
    verified_on: null,
  };
}

export function defaultSettings(): SettingsDraft {
  return {
    budget_usd: null,
    next_period: 'same',
    alerts: { expiring: true, exhausted: true, stale: true },
  };
}

/**
 * The key a card's price is stored under: its subscription, or - when the ownership is unknown -
 * the card itself. Two unowned cards never share a key, so nothing is merged by inference.
 */
export function priceKeyFor(card: PricePanelCard): string {
  const subscription = card.subscription.trim();
  return subscription === '' ? `card:${card.auth_index}` : `sub:${subscription}`;
}

/** Normalises a subscription label for comparison; labels keep their own spelling for display. */
function subscriptionIdentity(value: string): string {
  return value.trim().toLowerCase();
}

/** A draft from what the store already holds, with every card's price entry present. */
export function buildDraft(source: PricePanelSource): PricePanelDraft {
  const prices: Record<string, PriceValue> = {};
  for (const card of source.cards) {
    const key = priceKeyFor(card);
    if (prices[key] === undefined) prices[key] = emptyPriceValue();
  }
  return {
    cards: source.cards.map((card) => ({ ...card })),
    prices,
    settings: {
      ...source.settings,
      alerts: { ...source.settings.alerts },
    },
  };
}

/**
 * The value a price cell shows: the operator's figure when they entered one, otherwise the
 * catalog's official default when the type has one. The control is prefilled with this, and the
 * status label says where it came from, so the default is expressed by the value and never by a
 * sentence saying "leave blank to …" (AC-14, AC-15, AC-30).
 */
export function effectivePrice(group: PriceGroup): { priceUsd: number | null; grant: number | null; fromOfficial: boolean } {
  const entered = group.value.price_usd !== null || group.value.grant !== null;
  if (entered || group.value.status !== 'unset') {
    return { priceUsd: group.value.price_usd, grant: group.value.grant, fromOfficial: false };
  }
  if (group.official !== null && (group.official.price_usd !== null || group.official.grant !== null)) {
    return { priceUsd: group.official.price_usd, grant: group.official.grant, fromOfficial: true };
  }
  return { priceUsd: null, grant: null, fromOfficial: false };
}

/** Which of the four states a cell reads as (AC-15). */
export function displayState(group: PriceGroup): PriceDisplayState {
  if (group.value.status === 'verified') return 'verified';
  const entered = group.value.price_usd !== null || group.value.grant !== null || group.value.status === 'manual';
  if (entered) return 'manual';
  if (group.official !== null && (group.official.price_usd !== null || group.official.grant !== null)) {
    return 'official';
  }
  return 'unset';
}

/**
 * The i18n key for a cell's status label. The three operator states are AC-15's; the official
 * default carries the catalog's own checked date, not the operator's verification (AC-15).
 */
export function statusKey(state: PriceDisplayState): string {
  switch (state) {
    case 'official': return 'subscription_advice.price.official';
    case 'manual': return 'subscription_advice.price.filled';
    case 'verified': return 'subscription_advice.price.verified';
    case 'unset': return 'subscription_advice.price.pending';
  }
}

/** The date a status label interpolates: the catalog's checked day, or the verification day. */
export function statusDate(group: PriceGroup, state: PriceDisplayState): string | null {
  if (state === 'official') return group.official?.checked_on ?? null;
  if (state === 'verified') return group.value.verified_on;
  return null;
}

/** The grant's unit and period follow the subscription's own wording (AC-15, AC-48). */
export function grantUnitOf(group: PriceGroup): { unit: string; period: string } {
  if (group.value.grant_unit !== '' || group.value.grant_period !== '') {
    return { unit: group.value.grant_unit, period: group.value.grant_period };
  }
  if (group.official !== null) {
    return { unit: group.official.grant_unit, period: group.official.grant_period };
  }
  // Neither the operator nor the catalog named a unit: keep it blank for the cell to read as "to
  // fill" rather than invent "$ · month" for a catalog that recorded none (AC-15, AC-59).
  return { unit: '', period: '' };
}

/**
 * The panel's rows, class by class and subscription by subscription.
 *
 * Cards sharing a subscription collapse into one group, so its price and grant are drawn once and
 * never once per card (AC-60). A subscription that spans both classes appears in each class's
 * section under the same key; editing either edits the one entry, and the save still writes it once.
 */
export function classSections(draft: PricePanelDraft): ClassSection[] {
  const sections: ClassSection[] = [];
  for (const adviceClass of PANEL_CLASS_ORDER) {
    const cards = draft.cards.filter((card) => card.class === adviceClass);
    if (cards.length === 0) continue;
    const providers = uniqueValues(cards.map((card) => card.provider.trim()).filter((provider) => provider !== ''));
    const byKey = new Map<string, PriceGroup>();
    for (const card of cards) {
      const key = priceKeyFor(card);
      const existing = byKey.get(key);
      if (existing !== undefined) {
        existing.cards.push(card);
        if (existing.official === null && card.official !== null) existing.official = card.official;
        continue;
      }
      byKey.set(key, {
        key,
        subscription: card.subscription.trim() === '' ? null : card.subscription.trim(),
        cards: [card],
        official: card.official,
        value: draft.prices[key] ?? emptyPriceValue(),
      });
    }
    sections.push({ class: adviceClass, providers, groups: [...byKey.values()] });
  }
  return sections;
}

/** The read-only classification line: provider → class, never a model-group choice (AC-42, AC-48). */
export function classificationLines(draft: PricePanelDraft): Array<{ class: AdviceClass; providers: string[] }> {
  return PANEL_CLASS_ORDER
    .map((adviceClass) => ({
      class: adviceClass,
      providers: uniqueValues(
        draft.cards
          .filter((card) => card.class === adviceClass)
          .map((card) => card.provider.trim())
          .filter((provider) => provider !== ''),
      ),
    }))
    .filter((line) => line.providers.length > 0);
}

/**
 * The known subscriptions for the "which subscription" picker: the labels cards already carry, so
 * the operator picks an existing one or types a new one in the same control (impl-plan §11 ⑦).
 */
export function knownSubscriptions(draft: PricePanelDraft): string[] {
  const seen = new Map<string, string>();
  for (const card of draft.cards) {
    const label = card.subscription.trim();
    if (label === '') continue;
    const identity = subscriptionIdentity(label);
    if (!seen.has(identity)) seen.set(identity, label);
  }
  return [...seen.values()].sort((left, right) => left.localeCompare(right));
}

/**
 * Every field that is out of range. Price and grant may be zero (a free plan, a zero grant) but not
 * negative; the quality factor must be positive (AC-48, P10's `>0` check). An empty cell is never
 * an issue: every item may be left blank and the suggestion is still produced (AC-14, AC-47).
 */
export function validateDraft(draft: PricePanelDraft): ValidationIssue[] {
  const issues: ValidationIssue[] = [];
  for (const card of draft.cards) {
    const value = draft.prices[priceKeyFor(card)];
    if (value !== undefined) {
      if (value.price_usd !== null && value.price_usd < 0) issues.push({ auth_index: card.auth_index, field: 'price' });
      if (value.grant !== null && value.grant < 0) issues.push({ auth_index: card.auth_index, field: 'grant' });
    }
    if (!(card.quality > 0)) issues.push({ auth_index: card.auth_index, field: 'quality' });
  }
  if (draft.settings.budget_usd !== null && draft.settings.budget_usd < 0) {
    issues.push({ auth_index: '', field: 'budget' });
  }
  return issues;
}

export function canSaveDraft(draft: PricePanelDraft): boolean {
  return validateDraft(draft).length === 0;
}

/** The next-cycle usage factor the wire carries for each segmented choice (impl-plan §2.1). */
export function nextPeriodFactor(choice: SettingsDraft['next_period']): number {
  switch (choice) {
    case 'more': return 1.25;
    case 'double': return 2;
    case 'same': return 1;
  }
}

/**
 * The full save. Each subscription is written once with its price, grant and the quality of every
 * card that shares it; the number of cards never multiplies the price (AC-60). Unowned cards are
 * written as their own entries, never merged with one another (AC-60).
 */
export function buildSavePayload(draft: PricePanelDraft): PriceSavePayload {
  const byKey = new Map<string, SubscriptionWrite>();
  for (const card of draft.cards) {
    const key = priceKeyFor(card);
    const value = draft.prices[key] ?? emptyPriceValue();
    const existing = byKey.get(key);
    if (existing !== undefined) {
      existing.cards.push({ auth_index: card.auth_index, quality_factor: card.quality });
      continue;
    }
    const subscription = card.subscription.trim();
    // An untouched cell carries no operator unit, so the write states the unit and period that
    // apply - the catalog's when the operator typed nothing, and empty when neither named one
    // (AC-15, AC-59). It never invents "$ · month": an untouched official figure is left null too,
    // so the suggestion falls back to the catalog server-side rather than recording an override.
    const unit = value.grant_unit !== '' ? value.grant_unit : (card.official?.grant_unit ?? '');
    const period = value.grant_period !== '' ? value.grant_period : (card.official?.grant_period ?? '');
    byKey.set(key, {
      subscription_id: subscription === '' ? key : subscription,
      label: subscription === '' ? card.display_name : subscription,
      price_usd: value.price_usd,
      grant: value.grant,
      grant_unit: unit,
      grant_period: period,
      status: value.status,
      verified_on: value.verified_on,
      cards: [{ auth_index: card.auth_index, quality_factor: card.quality }],
    });
  }
  return {
    settings: {
      monthly_budget_usd: draft.settings.budget_usd,
      next_period_usage_factor: nextPeriodFactor(draft.settings.next_period),
      alerts: { ...draft.settings.alerts },
    },
    prices: { subscriptions: [...byKey.values()] },
  };
}

/**
 * Places a new value into a draft's price map, returning a new draft. Editing a cell always moves an
 * operator-entered figure to "entered, to verify" unless it was already verified - a changed figure
 * is no longer the one that was checked (AC-15).
 */
export function setPriceValue(draft: PricePanelDraft, key: string, patch: Partial<PriceValue>): PricePanelDraft {
  const current = draft.prices[key] ?? emptyPriceValue();
  const next: PriceValue = { ...current, ...patch };
  if (
    (patch.price_usd !== undefined || patch.grant !== undefined) &&
    next.status !== 'verified'
  ) {
    next.status = next.price_usd === null && next.grant === null ? 'unset' : 'manual';
  }
  return { ...draft, prices: { ...draft.prices, [key]: next } };
}

/**
 * Chooses the operator's state for one subscription (待填 / 已填待核对 / 已核对). Only "verified"
 * keeps a verification day; choosing any other state clears it so a stale date cannot read as if
 * this figure were checked (AC-15, AC-48). The figure itself is left as typed: picking a state never
 * invents or wipes a price.
 */
export function setPriceStatus(draft: PricePanelDraft, key: string, status: PriceStatus): PricePanelDraft {
  const current = draft.prices[key] ?? emptyPriceValue();
  const next: PriceValue = {
    ...current,
    status,
    verified_on: status === 'verified' ? current.verified_on : null,
  };
  return { ...draft, prices: { ...draft.prices, [key]: next } };
}

/** Sets the day the operator checked a price; empty clears it (only meaningful while verified). */
export function setPriceVerifiedOn(draft: PricePanelDraft, key: string, verifiedOn: string | null): PricePanelDraft {
  const current = draft.prices[key] ?? emptyPriceValue();
  const next: PriceValue = { ...current, verified_on: verifiedOn === '' ? null : verifiedOn };
  return { ...draft, prices: { ...draft.prices, [key]: next } };
}

/** Moves one card to another subscription (or none), keeping its own quality (AC-60). */
export function setCardSubscription(draft: PricePanelDraft, authIndex: string, subscription: string): PricePanelDraft {
  const cards = draft.cards.map((card) => (
    card.auth_index === authIndex ? { ...card, subscription } : card
  ));
  const prices: Record<string, PriceValue> = { ...draft.prices };
  const card = cards.find((entry) => entry.auth_index === authIndex);
  if (card !== undefined) {
    const key = priceKeyFor(card);
    if (prices[key] === undefined) prices[key] = emptyPriceValue();
    // Carry the figure with the card when it leaves an unowned slot, so moving it into a
    // subscription does not silently discard what the operator just typed. A card joining a
    // subscription with a price inherits that subscription's figure instead (AC-60).
    const previousKey = priceKeyFor(draft.cards.find((entry) => entry.auth_index === authIndex) ?? card);
    if (previousKey.startsWith('card:') && previousKey !== key && prices[previousKey] !== undefined) {
      const previous = prices[previousKey];
      if (prices[key].status === 'unset' && (previous.price_usd !== null || previous.grant !== null)) {
        prices[key] = { ...previous };
      }
      delete prices[previousKey];
    }
  }
  return { ...draft, cards, prices };
}

/** Moves a card's quality factor, clamped by the control to a positive value (AC-48). */
export function setCardQuality(draft: PricePanelDraft, authIndex: string, quality: number): PricePanelDraft {
  return {
    ...draft,
    cards: draft.cards.map((card) => (card.auth_index === authIndex ? { ...card, quality } : card)),
  };
}

export function setSettings(draft: PricePanelDraft, patch: Partial<SettingsDraft>): PricePanelDraft {
  return { ...draft, settings: { ...draft.settings, ...patch } };
}

function uniqueValues(values: string[]): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const value of values) {
    const identity = value.toLowerCase();
    if (seen.has(identity)) continue;
    seen.add(identity);
    result.push(value);
  }
  return result;
}

/**
 * A typed stand-in for the read P8/P10 will serve, used until the endpoints land.
 *
 * The five cards exercise the branches the panel draws: labour and planning sections, one
 * subscription shared by two cards (so the price appears once), three cards with an official default,
 * and two - the CMC pair - with none ("to fill"). None carries a personal label yet - ownership is
 * P15, so every card is drawn as company (AC-16). The shapes are the frozen contract's; only the
 * values are invented.
 */
export function pricePanelSource(): PricePanelSource {
  const usd = (price: number | null, grant: number | null, checked: string, url: string): OfficialDefault => ({
    price_usd: price,
    grant,
    grant_unit: 'usd',
    grant_period: 'month',
    source_url: url,
    checked_on: checked,
  });
  return {
    cards: [
      {
        auth_index: 'card-codex-1', display_name: 'Codex 卡', provider: 'codex', class: 'primary',
        subscription: 'Codex Pro', quality: 1,
        official: usd(20, 60, '2026-11-30', 'https://openai.com/chatgpt/pricing'),
      },
      {
        auth_index: 'card-claude-1', display_name: 'Claude 卡', provider: 'claude', class: 'primary',
        subscription: 'Claude Max', quality: 1,
        official: usd(100, 300, '2026-11-30', 'https://www.anthropic.com/pricing'),
      },
      {
        auth_index: 'card-cmc-1', display_name: 'CMC 卡', provider: 'commandcode', class: 'labor',
        subscription: 'Team 套餐', quality: 1, official: null,
      },
      {
        auth_index: 'card-cmc-2', display_name: 'CMC 备用卡', provider: 'commandcode', class: 'labor',
        // The same subscription as the card above: its price is counted once, not twice (AC-60).
        subscription: 'Team 套餐', quality: 1, official: null,
      },
      {
        auth_index: 'card-ollama-1', display_name: 'Ollama 卡', provider: 'ollama', class: 'labor',
        subscription: '', quality: 1,
        official: usd(30, 60, '2026-11-30', 'https://ollama.com/pricing'),
      },
    ],
    settings: defaultSettings(),
  };
}

/**
 * The default write until P10's endpoints land: resolves once the payload is accepted so the
 * drawer can close and its toast fire. It never mutates the draft, and it never talks to the
 * gateway - the shape is all this slice can verify.
 */
export async function mockSavePrices(_payload: PriceSavePayload): Promise<void> {
  await Promise.resolve();
}
