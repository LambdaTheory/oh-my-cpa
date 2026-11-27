# Frontend implementation notes: lending write path

- PRD `prd.md` v1.0 and contract `contract.md`; the advisory payload gains `write_enabled`, `managed_state` and `revert_*` and is otherwise unchanged.
- The title row lost "N 张要改 / 都不用改", card rows lost "要改 / 不用改", the header lost its tag and basis subtitle, and the sentence now names only the cards to change.
- The OAuth entry has two labels: "额度拆借 · N 张要改" and "额度拆借".
- "按推荐配置", its confirmation sheet, writing state, five user-facing result shapes (success, half-written, uncertain, nothing written, all skipped), the revert bar, the revert preview and both batch refusals live in `web/src/pages/quota/apply/` and `web/src/api/lendingWrite.ts`.
- Result copy reads `status` only: `APPLY_STATUS_KEYS` in `LendingWriteResult.tsx` is the one status-to-copy table; `already_applied` reads as in effect (and moves the held page like `applied`), `unknown` never reads as "not written", and `UNKNOWN_WRITE_STATUS` in `lendingWriteModel.ts` is the one place the contract's value is spelled.
- `needs_review` keeps the half-written buttons and adds "这批的记录没存全，请到卡详情核对现在的数字"; `interrupted` appears only in a stored adjustment record and never in a live dialog.
- The revert bar's N comes from the write response in the tab that wrote it; after a reload it reads `revert_card_count` from the pool, and only a payload without that field falls back to the number-free sentence (contract 7.2, AC-35).
- Deleted copy and its replacements are asserted in `scripts/test-lending-apply.ts` (outcomes, error codes), `web/tests/lending-apply.component.test.tsx` (sheet, results, undo, refusals), `web/tests/lending-advice.component.test.tsx` (deleted labels absent, kept copy present) and the `quota-lending` probe (the click-through).
- AC-12's "the page never writes CPA" is void; AC-30–AC-37 own the write path, and the probe proves one apply, one preview and one revert reach only the three contract endpoints.
