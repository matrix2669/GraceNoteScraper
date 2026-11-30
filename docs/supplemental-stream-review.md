# Supplemental stream review

Refresh streams still runs the pinned LineupARR matcher once at threshold 70. Its
returned scores, primary proposals, Confirm/Deny visibility and the established
95% export rules are unchanged. Backend retrieval adds additional plausible
streams to the same actionable queue from attributed service labels and the same successful inventory. Retrieval rank remains internal and is not a match score or probability.
Retrieval requires the complete attributed service identity after bounded provider,
quality and presentation cleanup. Extra brand, event, ordinal or geographic words,
foreign country contexts and playlist headers are rejected. Short labels such as
MAX, NFL, ESPN and Movies cannot retrieve every stream containing that word.
A repeated unknown provider prefix may be used only as supplemental retrieval
evidence when the same account and known group contain at least five distinct
service identities, at least three independently attributed target identities,
and at least 80% of the group’s distinct quality-collapsed names share it.
Ambiguous or missing group information does not establish a prefix. The full raw
name remains visible and is the only name saved after an explicit choice. This
retrieval evidence is not a LineupARR score and does not change primary matching,
automatic exclusions, or decisions.

The specific News 12 local-service/Plus, attributed Showtime truncation and WPIX
Rewind review paths remain available. AccuWeather NY has its own complete,
station-bound review descriptor; geographic suffixes are never removed generally.

Current definite opposing-feed exclusions resolve those names automatically:
they remain in **Automatic identity exclusions** and are omitted from pending
supplemental counts, groups and decision offers. No saved Deny is created.
Unknown/mixed stream feeds and ambiguous target feeds remain reviewable. Actual
saved choices, confirmation conflicts, history and Undo remain intact. The same
filter applies to consumer-impact extras and uses current target/raw-name/account
constraints; missing or stale automatic evidence cannot suppress a proposal.

The review shows eligible current service names with the station callsign, such as
**902 · HBO Hits (HBOHTHD)**. Primary **Matched using** evidence identifies
a member of the pinned consumer's exact alias lookup, preserving its normalization
and insertion order. It does not claim to identify a fuzzy winner. Fuzzy results omit unproven winning-alias attribution. Retrieval descriptors
are labelled **Name evidence**. Target feed and raw stream feed are separate; unknown
feed never inherits the target region. Eligible exact-ID descriptions and single-word
brands remain readable. Existing exact review descriptors take presentation precedence. Full feed and source warnings expand separately
from the original matcher reason, so a long explanation cannot prevent saving.
One server-owned union applies a single visible limit and pending count;
confirmed/denied history counts normalized review groups, not clicks or records.

Review the complete raw names, target station, accounts and physical stream IDs.
Confirm stores a full raw-name positive alias. Deny stores a channel-specific
literal exclusion even when there is no primary score. Both choices keep a
distinct internal origin and support merged chronological history and Undo. Equal literal names
are grouped with every captured physical member, including same-account duplicate
IDs. Primary decisions remain authoritative. A saved Confirm or Deny continues
to cover the same literal name when physical stream IDs change, within the same
source, connection and target identity. Literal equality ignores case and repeated
whitespace only; changed providers, punctuation, quality or feed names require
separate review. Additional same-name physical members remain disclosed as an
all-account ambiguity; historical IDs, scores and decisions are not rewritten.
Suppressed aliases stay suppressed.
Saved history expands to every raw spelling, account and physical stream ID,
including pending local choices. Positive alias suppression can be restored and
never removes a reviewed negative exclusion for that name.

Saved choices do not start a supplemental scan while any current review
cards remain, including cards outside the visible page. When the last choice
clears the full queue, the server runs a final check before marking the step
complete. Undo only removes the saved choice and reloads the cached review.
If the queue is empty but the current review remains incomplete, use **Final
check**. **Load more** never starts matching.

The final check uses the actual prospective JSON, protected baseline and last
successfully captured stream inventory. A 750 ms quiet period coalesces choices;
primary refresh has priority, obsolete work is cancelled, and one transient
retry is allowed. Checks may reveal more cards, which must then be resolved.
Confirmed names absent from the captured inventory appear in **Coverage
warnings**. Use **Remove** beside an absent name to clear only that saved
confirmation for the named target, without clearing other members of the
original group or starting a check. If a refresh finds the same name again
or changes the warning, removal must be retried on the current review.

Newly exposed extras enter the same Confirm/Deny queue; none are automatically
denied. Completed still-eligible offers survive a replacement-running check.
Identity/snapshot/evidence/inventory invalidation retires stale offers. Findings
include same-name sibling collateral matches, missed selected names, protected
conflicts and all-account limits. Entry-target correspondence preserves duplicate
names and numbers that serialize alike. Step6 stays incomplete during necessary
queued/running/stale/failed validation or unresolved findings. Generation remains
available, and saved choices remain durable independently of validation.

Full raw positive aliases still participate in fuzzy/normalized consumer matching.
They are not exact physical-stream associations. Current JSON cannot split
outcomes for identical names on different accounts or duplicate IDs. A literal
Deny affects that name for this channel across accounts. A successful check
protects only the captured inventory; a future name can match an existing alias.
The displayed profile uses pinned built-in/country/embedded aliases, specific
numbering and quality filtering off. Missing group-country metadata and differing
custom consumer settings are disclosed limits. Unchecked, stale, incomplete or
unresolved impact is advisory; explicit generation remains available.

Candidate admission requires the current source, connection, guide, evidence,
base inputs, inventory and reset generation. History survives restart; candidate
and impact memory does not. Changing source/connection or target station/feed
identity makes earlier supplemental selectors inactive. Source exclusion and
Undo do not reuse old operation receipts to resurrect a decision.
Durable persistence and the saved operation receipt publish under the same
builder/review locks, so a concurrent review read cannot discard an already-saved
choice's retry admission. Failed writes publish no saved receipt. Obsolete
uncommitted offers still retire, and Undo/source/snapshot/reset fences still apply.

## Existing alias storage and user-attested renames

`lineupindex` persists provider-scoped station facts and original provenance.
Its EvidenceView eligibility rules remain unchanged. Portable exact-ID evidence
already lives in `lineuparr/verified_station_catalog.json`, passes through
`ApplyEmbeddedCatalogs`, and contributes base aliases and service evidence.
Historical HBO/Cinemax names were missing there. The implementation extends that
registry, with USER-ATTESTED provenance and exact station plus current callsign
checks. It does not activate provenance-poor historical provider facts.

| Current service | East station / callsign | West station / callsign | Historical family |
| --- | --- | --- | --- |
| HBO Hits | 59368 / HBOHTHD | 59355 / HBOHHDP | HBO2, HBO 2 |
| HBO Drama | 59363 / HBODRHD | 59366 / HBODHDP | HBO Signature |
| HBO Movies | 59845 / HBOMVHD | 59847 / HBOMHDP | HBO Zone |
| Cinemax Hits | 59373 / CINEHHD | 59375 / CINHHDP | MoreMAX, More Max |

Feed-qualified aliases are separate. The registry also contains explicitly
attributed review-only descriptors for abbreviated services; these never enter
primary aliases. Its generator preserves user-attested entries separately from
regenerating the pinned public rows. These assertions are user evidence, not an
independently verified network announcement.

A single explicit internal East/West/Pacific label, such as `RK: HBO EAST 2`,
identifies a feed only when its entire residual service family belongs to that
exact target's current or approved historical evidence. The shared rule applies
to scored and inventory constraints. It preserves ordinals/subbrands, geographic
brands, code conflicts and repeated/mixed-region uncertainty. `US: HBO 2 HD`
remains unresolved. Canonical channel names, primary scoring and manual export
thresholds are unchanged.

Numeric decoration is never a catalog or feed join. For example, a source-bound
HDHomeRun physical stream can be reviewed as Showtime 2 East or West; the number
869 or 870 alone does not establish that identity on another account. News 12
regional services are offered for human selection, with Plus labelled distinctly.
Language, affiliate, subchannel, subbrand and regional differences remain visible.

## Validation and private replay

Public regression fixtures are synthetic. Optional retained replay accepts only
explicit private file paths, uses a temporary state store, and executes the pure
consumer modules without application/Django initialization. It verifies the
40-target feedback manifest: 43 accepted names / 44 physical pairs, all 17 News 12
review variants, and preservation of the captured 15 Denys and other supplied
prior decisions. Rejected or unendorsed feedback and experimental extra masks
are never seeded into production. The separate 40/240 consumer reports retain
remaining misses, extras and conflicts; retrieval success is not consumer success.

## News12 evidence limitation

The existing exact-station review descriptor displays News12 with callsignN12HD
and its conflicting provider name Estrella National TV. This does not repair its
active alias or matching/export relationship. The original Verizon PDF/positioned
row, region context and applicability are unavailable. No channel blacklist,
number-recovery quarantine or alias deletion is justified. ADR036 provider-local
recovery and ADR039 eligibility remain unchanged pending original-row evidence.

### Obsolete confirmation lifecycle

A successful explicit stream refresh also checks a separate retained-inventory
receipt. Matching and published JSON remain independent of this check. A saved
confirmation is eligible for retirement only if its original stream ID is gone
and no current stream has the same literal name (ignoring case and repeated
whitespace). Existing IDs, same-name replacements, denials, unresolved target
identity and opposing choices remain untouched. Inactive, stale or manual
streams are not treated as missing. Incomplete, empty, unsupported, stale or
changing evidence defers cleanup without failing the ordinary match review.

The first accepted inventory seeds a baseline. A candidate already absent at
bootstrap needs another complete refresh at least 60 seconds later. Once a
baseline is established, an ordinary noncatastrophic removal may retire on a
complete refresh. A loss of at least half the distinct names globally or for
any one account is held until three complete observations spanning at least five
minutes show that candidate still missing without a newly worsening loss. A
restored candidate cancels its hold; unrelated additions do not reset it. These
are built-in conservative safety intervals, not user-configurable settings.
Empty inventories are never used for absence. Later explicit refreshes retry
holds automatically; two consistent captures do not create a transactional
snapshot or guarantee no concurrent upstream change.

Each retirement has a private content-addressed pre-state backup and an atomic
append-only audit containing the original record and receipt provenance. Backup
or state-write failure preserves choices. Reset and source changes preserve the
audit but discard old pending evidence. Lifecycle cleanup does not regenerate,
publish or delete a LineupARR export. The review response reports lifecycle
status and counts; the original matcher and its scoring remain unchanged.

A failed explicit refresh clears pending hold continuity without changing user
choices; a later successful refresh starts fresh evidence. If that invalidation
cannot be saved, lifecycle evidence is treated as unsafe in the running process.
After any process restart, previously pending evidence is retained in the
private audit but is counted from the beginning. This conservative reset keeps
a storage failure from silently advancing a hold across restart.

Retirement is staged before it is committed. The application computes a private
proposed state, builds the complete review from the successful refresh's captured
sources, and checks the current source, choices and inventory again. Only then
are retirement and audit saved together, followed by publication of the prepared
review. A failed rebuild, cancelled request before commit, or stale final fence
cannot remove a confirmation. No live builder is swapped during preparation.
If the process or transport is lost after the atomic save, the audit and backup
identify the committed operation; restart requires a fresh review snapshot and
does not automatically restore retired confirmations. Published exports remain
unchanged throughout this process.
