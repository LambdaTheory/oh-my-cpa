import React from 'react';
import { AutoComplete, Button, InputNumber, Segmented, Select } from 'antd';
import { useT } from '../../i18n';
import { Switch } from '../../components/common/Switch';
import { AppDrawer } from '../../components/common/AppDrawer';
import { SectionHeading } from '../../components/common/SectionHeading';
import { getCredentialProviderMetadata } from '../../components/common/providerMetadata';
import { ExternalLinkOutlined } from '../../components/icons';
import { useOverlayHistory } from '../../hooks/useOverlayHistory';
import {
  buildDraft,
  buildSavePayload,
  canSaveDraft,
  classSections,
  classificationLines,
  displayState,
  effectivePrice,
  grantUnitOf,
  knownSubscriptions,
  mockSavePrices,
  pricePanelSource,
  setCardQuality,
  setCardSubscription,
  setPriceValue,
  setSettings,
  setPriceStatus,
  setPriceVerifiedOn,
  statusDate,
  type ClassSection,
  type PriceGroup,
  type PricePanelDraft,
  type PricePanelSource,
  type PriceSavePayload,
  type PriceStatus,
} from './pricePanelModel';
import styles from './pricePanel.module.css';

type SavePrices = (payload: PriceSavePayload) => Promise<void>;

interface PricePanelProps {
  open: boolean;
  onClose: () => void;
  /** What the panel edits; defaults to the typed stand-in until P8/P10 serve the real read. */
  source?: PricePanelSource;
  /** The write; defaults to the typed stand-in until P10's endpoint lands. */
  save?: SavePrices;
  /** Fired after a successful save; the page re-reads so the next update takes effect (AC-14). */
  onSaved?: () => void;
}

function classKey(adviceClass: 'primary' | 'labor'): string {
  return adviceClass === 'labor' ? 'subscription_advice.class.labor' : 'subscription_advice.class.primary';
}

/** "Codex · Claude" from provider keys; unknown keys fall back to their own capitalised name. */
function providerLabels(providers: string[]): string {
  return providers.map((provider) => getCredentialProviderMetadata(provider).label).join(' · ');
}

/** The three operator states a subscription can be set to; "official" is not one they pick. */
const PRICE_STATUS_OPTIONS: ReadonlyArray<{ value: PriceStatus; labelKey: string }> = [
  { value: 'unset', labelKey: 'subscription_advice.price.pending' },
  { value: 'manual', labelKey: 'subscription_advice.price.filled' },
  { value: 'verified', labelKey: 'subscription_advice.price.verified_label' },
];

/**
 * The operator's state control for one subscription: pick 待填 / 已填待核对 / 已核对, and - once
 * verified - the day it was checked (AC-15, AC-48). An official default only adds its source link
 * and checked day beside it; it is not a state the operator entered. A state chosen here writes
 * `status` / `verified_on` on the subscription's price.
 */
const StatusControl: React.FC<{
  group: PriceGroup;
  draft: PricePanelDraft;
  onDraft: (draft: PricePanelDraft) => void;
}> = ({ group, draft, onDraft }) => {
  const t = useT();
  const state = displayState(group);
  const officialDate = state === 'official' ? statusDate(group, state) : null;
  return (
    <div className={styles['status-control']} data-price-status={state}>
      <Select<PriceStatus>
        size="small"
        value={group.value.status}
        aria-label={t('subscription_advice.price.status')}
        popupMatchSelectWidth={false}
        onChange={(value) => onDraft(setPriceStatus(draft, group.key, value))}
        options={PRICE_STATUS_OPTIONS.map((option) => ({ value: option.value, label: t(option.labelKey) }))}
      />
      {group.value.status === 'verified' && (
        <input
          type="date"
          className={styles['status-date']}
          value={group.value.verified_on ?? ''}
          aria-label={t('subscription_advice.price.verified_on')}
          onChange={(event) => onDraft(setPriceVerifiedOn(draft, group.key, event.target.value))}
        />
      )}
      {officialDate !== null && group.official !== null && (
        <span className={styles['status-official']}>
          <span className={styles['status-text']}>{t('subscription_advice.price.official', { date: officialDate })}</span>
          {group.official.source_url !== '' && (
            <a
              className={styles['status-link']}
              href={group.official.source_url}
              target="_blank"
              rel="noopener noreferrer"
              data-price-official-link={group.official.source_url}
            >
              {t('subscription_advice.price.official_linked')}
              <ExternalLinkOutlined aria-hidden="true" />
            </a>
          )}
        </span>
      )}
    </div>
  );
};

/**
 * The grant's unit and period, written beside the amount so "300" never floats alone (AC-48).
 * The unit is the vendor's own word (usd, credit, …) and the period is one the DTO carries
 * (month, week, …); dollars read as "$", anything else as the unit word itself. When neither the
 * operator nor the catalog named a unit, the suffix is left off rather than guessing "$ · month"
 * (AC-15, AC-59).
 */
export function grantSuffix(unit: string, period: string): string {
  const trimmedUnit = unit.trim();
  const trimmedPeriod = period.trim();
  if (trimmedUnit === '' && trimmedPeriod === '') return '';
  const amount = trimmedUnit === 'usd' ? '$' : trimmedUnit;
  return [amount, trimmedPeriod].filter((part) => part !== '').join(' · ');
}

const SubscriptionRow: React.FC<{
  group: PriceGroup;
  draft: PricePanelDraft;
  onDraft: (draft: PricePanelDraft) => void;
  subscriptionOptions: string[];
}> = ({ group, draft, onDraft, subscriptionOptions }) => {
  const t = useT();
  const shown = effectivePrice(group);
  const grant = grantUnitOf(group);
  const grantSuffixText = grantSuffix(grant.unit, grant.period);
  const set = (patch: Parameters<typeof setPriceValue>[2]) => onDraft(setPriceValue(draft, group.key, patch));

  return (
    <div className={styles['sub-card']} data-price-group={group.key}>
      <div className={styles['sub-head']}>
        <StatusControl group={group} draft={draft} onDraft={onDraft} />
      </div>
      <div className={styles['sub-cards']}>
        {group.cards.map((card) => (
          <div className={styles['card-line']} key={card.auth_index} data-price-card={card.auth_index}>
            <span className={styles['card-name']}>{card.display_name}</span>
            <label className={styles['card-quality']}>
              <span className={styles['card-quality-label']}>{t('subscription_advice.price.quality')}</span>
              <InputNumber
                size="small"
                min={0.01}
                value={card.quality}
                aria-label={`${card.display_name} · ${t('subscription_advice.price.quality')}`}
                onChange={(value) => {
                  if (typeof value === 'number') onDraft(setCardQuality(draft, card.auth_index, value));
                }}
              />
            </label>
            <AutoComplete
              className={styles['card-subscription']}
              allowClear
              value={card.subscription}
              options={subscriptionOptions.map((label) => ({ value: label }))}
              placeholder={t('subscription_advice.price.subscription')}
              aria-label={`${card.display_name} · ${t('subscription_advice.price.subscription')}`}
              onChange={(value) => onDraft(setCardSubscription(draft, card.auth_index, value ?? ''))}
            />
          </div>
        ))}
      </div>
      <div className={styles['sub-figures']}>
        <label className={styles['figure']}>
          <span className={styles['figure-label']}>{t('subscription_advice.price.spend')}</span>
          <InputNumber
            min={0}
            step={1}
            value={shown.priceUsd}
            placeholder={t('subscription_advice.price.pending')}
            aria-label={t('subscription_advice.price.spend')}
            onChange={(value) => set({ price_usd: typeof value === 'number' ? value : null })}
          />
        </label>
        <label className={styles['figure']}>
          <span className={styles['figure-label']}>{t('subscription_advice.price.grant')}</span>
          <span className={styles['figure-inline']}>
            <InputNumber
              min={0}
              step={1}
              value={shown.grant}
              placeholder={t('subscription_advice.price.pending')}
              aria-label={t('subscription_advice.price.grant')}
              onChange={(value) => set({ grant: typeof value === 'number' ? value : null })}
            />
            {grantSuffixText !== '' && <span className={styles['figure-unit']}>{grantSuffixText}</span>}
          </span>
        </label>
      </div>
    </div>
  );
};

const ClassSectionBlock: React.FC<{
  section: ClassSection;
  draft: PricePanelDraft;
  onDraft: (draft: PricePanelDraft) => void;
  subscriptionOptions: string[];
}> = ({ section, draft, onDraft, subscriptionOptions }) => {
  const t = useT();
  const providersLabel = providerLabels(section.providers);
  return (
    <div className={styles.section} data-price-section={section.class}>
      <SectionHeading
        title={t('subscription_advice.price.group', { class: t(classKey(section.class)), providers: providersLabel })}
      />
      {section.groups.map((group) => (
        <SubscriptionRow
          key={group.key}
          group={group}
          draft={draft}
          onDraft={onDraft}
          subscriptionOptions={subscriptionOptions}
        />
      ))}
    </div>
  );
};

/**
 * The fill-price panel (5.5, AC-14, AC-48).
 *
 * The page header and a class cell's "fill prices" open this one drawer. The evidence panel's
 * "to fill" entry is opened from the same handler once that panel lands (P13); it is not mounted on
 * this branch, so this panel does not claim it yet. It lists the cards by class, each subscription's
 * price once however many cards share it (AC-60); the classification is shown read-only by provider
 * and offers no model-group switch; each subscription carries a 待填 / 已填待核对 / 已核对 state and,
 * once verified, the day it was checked (AC-15, AC-48); the budget, next-cycle usage and the three
 * alert switches are the rest of the panel. A blank panel saves and the suggestion is still produced
 * (AC-14, AC-47); a save takes effect at the next update (AC-14).
 */
export const PricePanel: React.FC<PricePanelProps> = ({ open, onClose, source, save = mockSavePrices, onSaved }) => {
  const t = useT();
  useOverlayHistory({ isOpen: open, onClose });

  const [baseSource] = React.useState<PricePanelSource>(() => source ?? pricePanelSource());
  const [draft, setDraft] = React.useState<PricePanelDraft>(() => buildDraft(source ?? pricePanelSource()));
  const [saving, setSaving] = React.useState(false);

  // Re-seed from the source whenever the drawer opens and the source changed: a panel reopened
  // after a save must start from what was stored, not from a stale in-memory draft.
  React.useEffect(() => {
    if (!open) return;
    setDraft(buildDraft(baseSource));
  }, [open, baseSource]);

  const sections = React.useMemo(() => classSections(draft), [draft]);
  const classifications = React.useMemo(() => classificationLines(draft), [draft]);
  const subscriptions = React.useMemo(() => knownSubscriptions(draft), [draft]);
  const issuable = canSaveDraft(draft);

  const handleSave = React.useCallback(async () => {
    setSaving(true);
    try {
      // P10's handler refuses a negative figure; the panel refuses before the round trip (AC-48).
      if (!canSaveDraft(draft)) return;
      await save(buildSavePayload(draft));
      onClose();
      onSaved?.();
    } finally {
      setSaving(false);
    }
  }, [draft, onClose, onSaved, save]);

  return (
    <AppDrawer
      open={open}
      onClose={onClose}
      width="wide"
      title={(
        <span className={styles['drawer-title']}>
          <span>{t('subscription_advice.price.title')}</span>
          <span className={styles['drawer-note']}>{t('subscription_advice.price.note')}</span>
        </span>
      )}
      footer={(
        <>
          <Button type="primary" onClick={handleSave} loading={saving} disabled={!issuable} data-price-save="true">
            {t('common.save')}
          </Button>
        </>
      )}
      footerStart={<span className={styles['footer-note']}>{t('subscription_advice.price.effective_next_update')}</span>}
    >
      <div className={styles.panel} data-price-panel="true">
        <dl className={styles.classification} data-price-classification="true">
          <div className={styles['classification-head']}>
            <dt className={styles['classification-title']}>{t('subscription_advice.price.classification')}</dt>
            <dd className={styles['classification-note']}>{t('subscription_advice.price.classification_note')}</dd>
          </div>
          {classifications.map((line) => (
            <div className={styles['classification-line']} key={line.class} data-price-class={line.class}>
              <dt className={styles['classification-name']}>{t(classKey(line.class))}</dt>
              <dd className={styles['classification-providers']}>{providerLabels(line.providers)}</dd>
            </div>
          ))}
        </dl>

        {sections.map((section) => (
          <ClassSectionBlock
            key={section.class}
            section={section}
            draft={draft}
            onDraft={setDraft}
            subscriptionOptions={subscriptions}
          />
        ))}

        <div className={styles.settings} data-price-settings="true">
          <label className={styles['setting-row']}>
            <span className={styles['setting-label']}>{t('subscription_advice.price.budget')}</span>
            <span className={styles['setting-inline']}>
              <InputNumber
                step={1}
                value={draft.settings.budget_usd}
                placeholder={t('subscription_advice.price.budget_unlimited')}
                aria-label={t('subscription_advice.price.budget')}
                onChange={(value) => setDraft(setSettings(draft, { budget_usd: typeof value === 'number' ? value : null }))}
              />
              <span className={styles['setting-unit']}>{t('subscription_advice.price.per_month')}</span>
            </span>
          </label>
          <div className={styles['setting-row']}>
            <span className={styles['setting-label']}>{t('subscription_advice.price.next_period')}</span>
            <Segmented
              value={draft.settings.next_period}
              aria-label={t('subscription_advice.price.next_period')}
              onChange={(value) => setDraft(setSettings(draft, { next_period: value as PricePanelDraft['settings']['next_period'] }))}
              options={[
                { value: 'same', label: t('subscription_advice.price.next_period_same') },
                { value: 'more', label: t('subscription_advice.price.next_period_more') },
                { value: 'double', label: t('subscription_advice.price.next_period_double') },
              ]}
            />
          </div>
          <div className={styles['setting-row']}>
            <span className={styles['setting-label']}>{t('subscription_advice.price.alerts')}</span>
            <div className={styles['alert-switches']}>
              {(['expiring', 'exhausted', 'stale'] as const).map((kind) => (
                <label className={styles['alert-toggle']} key={kind}>
                  <Switch
                    aria-label={t(`subscription_advice.alert.${kind}`)}
                    checked={draft.settings.alerts[kind]}
                    onChange={(checked) => setDraft(setSettings(draft, { alerts: { ...draft.settings.alerts, [kind]: checked } }))}
                  />
                  <span>{t(`subscription_advice.alert.${kind}`)}</span>
                </label>
              ))}
            </div>
          </div>
        </div>
      </div>
    </AppDrawer>
  );
};
