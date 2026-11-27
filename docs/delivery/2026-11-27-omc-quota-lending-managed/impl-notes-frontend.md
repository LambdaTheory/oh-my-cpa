# Frontend implementation notes: lending write path

- PRD `prd.md` v1.0 and contract `contract.md`; the advisory payload gains `write_enabled`, `managed_state` and `revert_*` and is otherwise unchanged.
- The title row lost "N 张要改 / 都不用改", card rows lost "要改 / 不用改", the header lost its tag and basis subtitle, and the sentence now names only the cards to change.
- The OAuth entry has two labels: "额度拆借 · N 张要改" and "额度拆借".
- "按推荐配置", its confirmation sheet, writing state, five user-facing result shapes (success, half-written, uncertain, nothing written, all skipped), the revert bar, the revert preview and both batch refusals live in `web/src/pages/quota/apply/` and `web/src/api/lendingWrite.ts`.
- Result copy reads `status` only: `APPLY_STATUS_KEYS` in `LendingWriteResult.tsx` is the one status-to-copy table; `already_applied` reads as in effect (and moves the held page like `applied`), `unknown` never reads as "not written", and `UNKNOWN_WRITE_STATUS` in `lendingWriteModel.ts` is the one place the contract's value is spelled.
- `needs_review` keeps the half-written buttons and adds "这批的记录没存全，请到卡详情核对现在的数字"; `interrupted` appears only in a stored adjustment record and never in a live dialog.
- The revert bar's label follows `lending.pools[].revert_source`: `auto` reads "最近一次调节 · 撤回"; anything else, including a payload without the field, keeps the manual "刚刚按推荐配置了 N 张 · 撤回" (or the number-free sentence).
- Result titles are judged from the cards, not the batch label: at least one card in effect with no failure, unattempted or uncertain card reads "写好了" even when the rest were skipped. A skipped row keeps its own reason ("建议变了，这次没写" for `skipped_advice_changed`), and the success footer adds "重新看清单" when any card was skipped.
- A one-card retry that succeeds says "这一张已生效，后面 N 张还没写" while cards behind it stay unwritten; when nothing follows, the result reads as a written batch ("写好了", every row "已生效") rather than "这一张已生效" (PRD v1.0.3, 6.3). The page keeps "按推荐配置" for the cards that still need a change.
- The revert result has no "撤回已写的"; a half-written revert offers "重试失败的那张" and "先放着" ("重试这张" when the row is uncertain), and an `already_restored` row reads "现在已经是写之前的数字，不动它".
- The revert bar's N comes from the write response in the tab that wrote it; after a reload it reads `revert_card_count` from the pool, and only a payload without that field falls back to the number-free sentence (contract 7.2, AC-35).
- Deleted copy and its replacements are asserted in `scripts/test-lending-apply.ts` (outcomes, error codes), `web/tests/lending-apply.component.test.tsx` (sheet, results, undo, refusals), `web/tests/lending-advice.component.test.tsx` (deleted labels absent, kept copy present) and the `quota-lending` probe (the click-through).
- AC-12's "the page never writes CPA" is void; AC-30–AC-37 own the write path, and the probe proves one apply, one preview and one revert reach only the three contract endpoints.
