# ADR 0122: OMC writes one credential field: priority

- Status: Accepted
- Date: 2026-11-27

## Context

The console has been read-only toward the gateway's credentials. It normalizes quota
readings and projects a lending recommendation, but it never writes anything back. The
lending page now offers two operator actions: apply the recommended order to one pool,
and hand a provider to managed hosting so the console keeps applying the recommendation
on its own. That widens the product boundary: OMC may write to a live gateway, and in
managed hosting it may do so unattended for weeks.

The recommendation is one integer per credential: a priority. Everything else about the
credential - its weight, the routing policy, whether it is enabled, its upstream secret
and every other setting - stays outside this feature. Managed hosting nevertheless runs
on its own timetable, possibly while nobody is watching. The failure modes are what make
this consequential: a wrong number can starve a credential or move traffic to the wrong
one; a write can race an operator's manual edit; a batch can stop halfway and leave an
order nobody intended; a restart can lose track of what was written; and a busy gateway,
a rejected patch or a failed record must not be mistaken for success.

## Decision

**Boundary.** OMC writes exactly one field, `priority`, on credentials the operator
named. It does not change weights, the schedule, the enabled flag, routing or any other
setting, and it never creates, deletes or reconfigures a credential. A pool's target
numbers still come from the single lending projection the page reads; the feature adds
no second scoring rule.

**Server-computed targets.** The write engine recomputes every target from a fresh
projection inside the write window. The number in the request is only checked against
that projection; a mismatch skips the card instead of writing it. The browser cannot
choose a number the server would not have chosen.

**Write window.** One pool's batch takes the global management write gate once, for the
whole batch. The managed loop uses the same gate, so an operator action and a background
pass cannot interleave. A caller that cannot enter the gate writes nothing; a gateway
that is merely busy is a "try later", not a failure of the feature.

**Pre-write check.** Immediately before a card is written, the engine reads the
credential's current priority and compares it with the value the confirmation sheet
showed. A different value skips the card and reports that someone just changed it.

**Record before write.** The batch row and the value-level attempt are written before
the gateway is touched; if the record cannot be written, the write does not happen. A
successful write then completes the record. The ledger is value-level and append-only:
one row per card per attempt, carrying the old value, the target, the result and the
error code.

**Snapshot and revert.** Before the first patch the engine stores each card's original
priority, including "unset". A batch stays revertible for a bounded window. A revert
restores only the cards that batch actually wrote and whose current value is still the
one it wrote; a card edited since is left alone and reported. Reverting is itself a
recorded batch and cannot be reverted.

**Detect a change OMC did not make.** The "last value OMC set" baseline is stored per
credential and updated after every successful write, including a revert and the initial
configuration at join time. Before each managed write the loop compares every card with
that baseline. One mismatch pauses the whole provider: the loop cannot distinguish an
operator edit from a gateway restart that came back with an older value, and guessing
would overwrite a human decision. Resuming rebaselines from the current numbers.

**Stop on error.** A failed write is retried a bounded number of times in the same pass;
a continued failure moves the provider to failed and pauses it rather than looping. A
transport failure is not evidence that the cards changed, so it leaves them for the next
pass. Two readings must agree before a change is written at all, so a single noisy
reading cannot reach the gateway.

**Bounded rate.** One pool is adjusted at most once per configured interval, and one
card at most a configured number of times per calendar day. Reaching the daily cap
pauses the provider and notifies, rather than silently stopping.

**Master switch, closed by default.** The feature has a web switch that starts off and a
deployment-side switch that overrides it. While either says off, the server refuses every
write this feature would make - including a revert - and only the actions that stop
something (pause, pause all, exit) and the reads remain available. The background loop
checks the same switch at the start of every pass and pauses every managed provider with
a stable reason. Turning the switch back on does not resume anything; each provider has
to be resumed explicitly. The switch is read through one function, so the console, the
loop and the engine cannot disagree about whether writing is allowed.

**Emergency stop.** Pausing one provider, pausing all and exiting managed hosting are
always available, write nothing, and leave the numbers already written untouched.

**Restart.** Provider state, pending proposals, the pending confirmation, the daily cap
and the baseline all survive a restart. A write the previous process left in flight is
reconciled to paused for verification, never retried blind. Shutdown joins the loop
before the database closes, because a pass updates the same rows.

**No routing.** OMC does not enter the request path, does not select a credential for a
request and does not change CPA's routing weights or schedule. Priority ordering inside
a pool remains CPA's behavior; this feature only sets the numbers the lending projection
already recommends.

## How this reads the zero-destructive adoption rule

Zero-destructive adoption forbids wiping, overwriting or mutating pre-existing
configuration OMC does not own, and requires a restorable copy before an ordinary
configuration write. This feature does not edit the configuration document, so that rule
is honored by a different mechanism: the write names one field on explicitly named
credentials, the previous value is stored before the patch, the write is checked against
a fresh server-side projection and against the value the operator saw, the result is read
back, and the stored snapshot plus the revert path is the restorable copy. A credential
the operator did not hand over is untouched.

## Facts this decision does not verify

- A persist failure between the gateway's acknowledgement and the read-back cannot be
  observed by this process. The record-before-write rule makes that window small and
  refuses a write whose ledger entry cannot be created, but it cannot make a disk failure
  invisible.
- The guard rails assume a gateway priority is the only ordering input inside a pool and
  that a patch is accepted per credential. A gateway that also orders by another field,
  or that applies a patch partially, would make the recommended order approximate. The
  rule remains "better to do nothing than to do something wrong": a mismatch or an
  unreadable result stops the provider instead of being retried as if it succeeded.

## Consequences

Operators can keep a pool's order aligned with its quotas without watching the page, and
can still stop everything simply and completely. The project now owns a durable,
value-level write ledger, a snapshot/revert path and a persisted state machine; those are
new operational surfaces that must stay correct. The gateway remains the source of truth
for the current numbers, and OMC remains outside the request path.
