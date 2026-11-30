# Vendored Lineuparr matcher

The unmodified `fuzzy_matcher.py` and `matching_core.py` come from
PiratesIRC/Dispatcharr-Lineuparr-Plugin revision
`c766a6bb582ca8ef28ae9548d83af1e61f6cde5d` (PR #26). They were compared
byte-for-byte with the installed Lineuparr beta.5 on 2026-09-07.
The upstream MIT license is included in LICENSE.

SHA-256:

- fuzzy_matcher.py: `04c66ac8156f5cbdd7a8c43a9ea0b8ae83ef1a89888d15da5e6a5ae3fa39ee91`
- matching_core.py: `33ca1c61dad02d16a9362dab4e4f3b1edb3347db0a377eae592b44812449231d`

`runner.py` is GraceNoteScraper's adapter. It creates one matcher at 70,
precomputes unique stream names once, and returns every accepted pair with the
consumer's returned score. There is no second Exact/95 pass in primary prediction and no Go score
adjustment or EPG-based candidate admission.

The input profile uses the active lineup's country, channel numbers, and base
embedded aliases. Optional quality filtering, custom ignored tags, external
consumer alias catalogs, and provider-group country overrides are not supplied.
Score equivalence requires the same source revision and inputs; changing
Lineuparr's optional settings can change results. Generated review aliases and
exclusions are applied after scoring, so saved decisions do not alter the scan.

The consumer can boost a name accepted at threshold 70 from 91 to 96, even when
an independent threshold-95 run would reject it before boosting. This adapter
deliberately retains that returned 96 under the operator-selected single-pass
contract. Equal returned scores are not proof of identical threshold admission.

Go embeds the scripts and extracts them into a private temporary directory for
each refresh. Python runs with isolated imports, a minimal environment, a
five-minute deadline, and bounded output (64 MiB / 250000 pairs). The temporary
files are removed after exit. Normal reads and decisions do not spawn Python. Channel removals reuse the remaining cached pairs; additions or re-inclusions hide results until explicit refresh.

Docker supplies Python 3.13 and RapidFuzz 3.14.5. Native installations need
Python 3 (set LINEUPARR_MATCHER_PYTHON to its executable if necessary).
RapidFuzz is optional for native use; the canonical fallback returns the same
similarity calculation but can be slower.

When upgrading: replace both canonical files unchanged, retain their license,
update the revision in embed.go and runner.py, update hashes here and in the
provenance test, and run Go/Python integration tests against the intended
consumer revision. Existing saved reviews retain their historical revision;
use Undo and refresh to review them with the new matcher.

## Exact export-impact adapter

`impact_runner.py` is a separate GraceNoteScraper adapter invoked by the
background name and supplemental validation workers. It decodes real
export JSON, runs baseline and prospective lineups at Exact95 against the same
captured names and group-country metadata, and returns names without assigning
scores to supplemental proposals. The primary runner is unchanged.
Results carry the category and entry position from the decoded JSON. The Go
export keeps an internal target ID through the same stable sorting, omitted from
the consumer JSON, so duplicate names and normalized numbers cannot merge impact
results. The adapter reports every exported occurrence; comparison includes
collateral changes and protected conflicts on targets without supplemental saves.

The unchanged `aliases.py` from the same installed pinned revision supplies the
consumer's built-in and country aliases. SHA-256:
`b9d07af27658da4ee0a74fc996611d368b2332538ddef77403b1553321a42b3b`.
Its upstream MIT license is the included LICENSE. The explicit profile uses
specific numbering (no number boost), embedded aliases, quality filtering off,
and no custom aliases/settings. Missing group-country metadata is reported.
A comparison reuses the same in-process normalization and exact row matches
across its before/after phases. Across successful checks, a bounded in-memory
cache in the owning review server is scoped to one exact captured stream list
and its group-country data. Reuse requires the same name, matching country,
effective pooled aliases and exclusions. The adapter still emits each row's
current category, number and position. A changed stream list clears entries;
late, failed and cancelled runs do not populate a newer cache. The cache is not
a validation receipt, and does not bypass any review snapshot or save guard.

Ordinary reads or exports do not launch the adapter. Durable decisions can
queue the background validator without waiting for it. The same process
isolation, deadline and bounded-output rules apply. Cancellation/failure never
writes decisions or publishes a lineup.
