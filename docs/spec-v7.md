# Corpoethics quiz redesign spec (v7)

Dec 14, 2026 · @Austin

## Summary and scope

Rebuild the quiz around the data Corpoethics actually has. Today the quiz asks importance ratings about ten fixed issues, several of which have almost no evidence behind them, then promises a fit score and swaps that the data can't support. The redesign:

1. **Asks only about issues the data can answer.** A nightly gate reads the consumer coverage report (spec v6, section 1) and decides which issues appear.
2. **Measures values with real cases, not importance ratings.** Each issue is introduced by a short, verified, real case, and the reader says how much it bothers them. The cases come from a curated, rotating set, not from the reader's own companies.
3. **Asks about real votes for politics.** The reader says how they would have voted on actual roll calls. They are placed on the two axes by the same arithmetic used for lawmakers, so reader and company positions are directly comparable.
4. **Turns the report into a mirror.** It shows who's behind the reader's products, what the reader cares about, what's on record for their companies, and where those disagree. It says plainly when no records were found. Swaps are removed.

**For:** a coding agent working across the Go API (`internal/`), seeds (`seed/`), migrations, and the SvelteKit app (`web/`).

**Read first:** `docs/coverage-consumer-2026-12-14.md`, `docs/spec-v6.md`, `docs/spec-v3.md` (current quiz and scoring), `docs/spec-v5.md` (mobile quiz layout, which this spec keeps), `docs/spec-v4.md` (map handoff), `seed/quiz_values.yaml`, `seed/quiz_politics.yaml`, `internal/sources/rollcall/positions.go`, `internal/api/handlers_quiz.go`, `internal/api/handlers_profiles.go`, `internal/report/report.go`, `web/src/routes/quiz/+page.svelte`, `web/src/routes/r/[id]/+page.svelte`.

**Out of scope:** new data sources (spec v6), the map page itself (spec v4 and the alignment-map spec), visual restyling. The retro theme, colour roles (olive means "you") and the mobile one-question-per-screen pattern carry over unchanged.

### What the data supports today

From `docs/coverage-consumer-2026-12-14.md` (44,277 consumer-reachable parents):

| Issue | Parents with any evidence | Distinct scores | Main sources |
| --- | ---: | ---: | --- |
| Product safety | 648 | 24 | openFDA, NHTSA |
| Pollution | 611 | 75 | ECHO, TRI |
| Union busting | 540 | 33 | NLRB |
| Tax (cash tax rate) | 523 | 55 | SEC XBRL (metric) |
| Climate | 343 | 87 | GHGRP, Wikirate (metrics) |
| Wage theft | 290 | 38 | WHD |
| Privacy and data | 271 | 97 | CA breach, HHS |
| Fraud and deception | 169 | 33 | CFPB (metric), CPR |
| Supply-chain abuse | 140 | 58 | Wikirate (metric) |
| Conflict and sanctions | 92 | 4 | OpenSanctions |
| Predatory finance | 74 | 33 | CFPB (metric) |
| Antitrust, discrimination, securities fraud, bribery, forced and child labor, worker safety, animal welfare, deforestation | 12–51 each | 3–47 | mostly Wikipedia, CPR |

Two facts shape everything below:

- **Most products a reader names will have no records.** Even the best-covered issue reaches 3.7% of consumer reach. "No records found" is the normal case, and the report must present it honestly rather than as a clean bill of health.
- **The current score treats no evidence as a perfect score.** The incident component is `100 − 100 × percentile`, so a company with zero incidents scores about 100. The report must stop treating that as a positive finding (section 6.1).

Politics: 453 companies have a PAC position on both axes, 43 on one. A further 611 have a two-axis employee-giving position, which is not used until Austin decides (section 9, question 1).

---

## 1. Flow

| Step | Screen | Shown in modes |
| --- | --- | --- |
| `start` | Setup: mode (Values / Politics / Both) and length (Short / Medium / Long) | All |
| `stuff` | Your stuff: search, browse, free text, usage | All |
| `values` | One card per available issue | Values, Both |
| `politics` | One card per bill | Politics, Both |
| `check` | Review: products grouped matched / ambiguous / unmatched, plus "Your answers" | All |
| `done` | Report ready (links, save state) | All |

Products move to the front. The reader's own stuff is the hook, and putting it first makes the questions feel like they're about something.

Unchanged from the current quiz: the progress bar (now counting `stuff` as a step), shallow history entries, `step` and `q` URL parameters, fixed mobile footer, report-ready screen, edit links, and token handling. The step order changes, so update the progress segments, Back targets and deep-link rules in `+page.svelte` to match the table. Bump the draft key to `corpoethics.quiz.draft.v4`; a v3 draft is discarded with no message.

---

## 2. Values: issue gate

### 2.1 Which issues are available

Add `config/quiz.yaml`:

```yaml
values_gate:
  min_parents_with_any: 100      # with_any in the consumer coverage report
  min_distinct_scores: 15
  max_conflicting_chain_share: 0.15   # conflicting_chain_records / evidence records for the issue
  include_metric_only_issues: true    # see open question 2
lengths:
  short:  { max_issues: 5 }
  medium: { max_issues: 8 }
  long:   { max_issues: 12 }
```

A nightly job, run right after `ce coverage consumer`, writes the result to a new table `quiz_issue_availability (issue_code, available, rank, with_any, distinct_scores, conflicting_share, computed_at)`. Rank is by `weighted_with_any`, then `with_any`. An issue also needs at least one **active** case card (section 3) to be available.

With today's numbers and these thresholds, nine issues pass: product safety, pollution, union busting, tax, climate, wage theft, privacy, fraud, and supply-chain abuse. Short asks the top five. If the open questions remove metric-only evidence from scoring, tax and supply-chain abuse drop out automatically.

Add `ce quiz gate [--dry-run]`, which runs the same computation and prints each issue with its numbers and the rule it passed or failed; without `--dry-run` it writes the table. The nightly job calls it.

`GET /v1/quiz` reads this table. It never computes coverage itself. If the table is empty (first deploy, failed job), fall back to the last non-empty result; if there has never been one, Values is unavailable and Setup says so.

### 2.2 Issue copy

Replace `seed/quiz_values.yaml` with `seed/quiz_issues.yaml`, one entry per leaf issue (all 21, so an issue can become available without a code change):

```yaml
- issue_code: labor.wage_theft
  label: "Wage theft"
  plain: "Not paying workers what they're owed, like unpaid overtime or minimum-wage violations."
```

`plain` is one sentence, at most 120 characters, and is shown on the card under the case.

---

## 3. Values: case cards

### 3.1 What a card shows

```
WAGE THEFT
In 2023, the Labor Department found [Company] owed $1.2M in back wages
to 340 warehouse workers for unpaid overtime.
Settled · Source: U.S. Department of Labor ↗

Not paying workers what they're owed, like unpaid overtime or
minimum-wage violations.

How much does this kind of thing bother you?
( Not much )  ( It bothers me )  ( It bothers me a lot )
```

- The case is the example; the question is about the **kind of thing**, and the answer is stored per issue.
- Exactly three answer buttons, stored as `0`, `1`, `2`. No skip: every available issue needs an answer, as today.
- The company in a case may or may not be one the reader uses. Do not say either way on the card.

### 3.2 The case pool

Add `seed/quiz_cases.yaml`. Each issue has 3–5 cases; the session shows one per issue.

```yaml
- id: wage_theft_2023_example
  issue_code: labor.wage_theft
  kind: incident            # incident | metric
  source: whd
  source_record_id: "1234567"
  company_entity_slug: example-co
  headline: "In 2023, the Labor Department found Example Co owed $1.2M in back wages to 340 warehouse workers for unpaid overtime."
  status_label: Settled
  source_url: "https://…"
  verified_by: austin
  verified_on: 2026-12-20
```

Rules, checked by `go test ./internal/seed` (shape) and by `ce quiz cases check` (against the database):

- **Incident cases:** the referenced incident exists, carries the case's issue, is not `dismissed` or `overturned`, has status `adjudicated`, `admitted` or `settled` (no allegations or open charges), was announced in the last 10 years, and resolves to the named company.
- **Metric cases:** the referenced rating row exists for the issue and year, and the headline states the number and what it is compared against ("among the highest 10% of food manufacturers"). Never call a metric a violation.
- `headline` is at most 180 characters, written in plain language, and contains the year, the company name and the finding. No adjectives like "shocking" or "egregious".
- `verified_by` and `verified_on` are required. A case is **active** only if it passes the database check and was verified in the last 12 months. Inactive cases are never served.
- `ce quiz cases check` runs nightly after scoring and logs each inactive case with the reason.

### 3.3 Finding candidate cases

Add `ce quiz cases suggest --issue <code> [--limit 20]`, which prints candidate incidents or metric rows to help Austin write the pool. Rank candidates by: consumer `reach_count` of the parent (well-known companies first), severity, recency, and status (adjudicated first). Exclude any incident whose ownership chain to the parent is flagged as conflicting. Print the source URL and the full ownership path, so the chain can be checked by eye before the case is written.

The agent writes no case headlines itself. It may draft them for Austin to edit, in a separate file `seed/quiz_cases.draft.yaml` that is never loaded.

### 3.4 Rotation

`GET /v1/quiz?seed=<n>` picks one active case per available issue with a deterministic choice from `seed`. The client generates the seed once per draft and keeps it in the draft, so reloading shows the same cases. The chosen case IDs are stored with the profile (section 5) for provenance and display.

### 3.5 Weights

Answers become issue weights as follows:

| Answer | Weight |
| --- | --- |
| Not much (`0`) | 0 |
| It bothers me (`1`) | 0.5 |
| It bothers me a lot (`2`) | 1.0 |

**Top three.** If the reader answers "a lot" to four or more issues, one extra screen at the end of the values step asks them to pick up to three that matter most. Picked issues keep 1.0; the other "a lot" issues get 0.75. The screen is skippable ("They all matter equally"). This keeps weights from going flat when everything bothers someone.

Unasked and unavailable issues have weight 0, as today.

---

## 4. Politics: real votes

### 4.1 Bills instead of statements

Replace `seed/quiz_politics.yaml` with `seed/quiz_bills.yaml`. Each card is one bill vote, which may have a House and a Senate roll call:

```yaml
- id: ira_2022
  title: "Inflation Reduction Act (2022)"
  plain: "Set a 15% minimum tax on large corporations, let Medicare negotiate some drug prices, and funded clean-energy tax credits."
  topic: Taxes and spending
  axis: economy
  yea_direction: 1        # +1: voting yes means more government on this axis
  lists: [short, medium, long]
  votes:
    - { congress: 117, chamber: house,  roll: 867 }
    - { congress: 117, chamber: senate, roll: 853 }
```

The question: **"How would you have voted?"** Answers: `yea`, `nay`, `unsure`. Unsure is the replacement for Skip and contributes nothing.

**Bill selection rules** (tested in `internal/seed`):

- Start from the distinct roll calls already in `quiz_politics.yaml`. A roll call appears in at most one bill.
- Prefer single-subject votes (amendments, standalone bills) over omnibus bills. A bill whose `plain` text needs more than one clause per subject is a sign it bundles too much; flag it in a comment.
- Balance per length: Short 6 (3 economy, 3 choices), Medium 12 (8 economy, 4 choices), Long 20 (14 economy, 6 choices). Within each axis, `yea_direction` is split as evenly as the count allows, so a reader who votes yes on everything does not land at a pole.
- `plain` is at most 160 characters and describes what the bill does, not who supported it. No party names, no sponsors.

The agent drafts `title` and `plain` from the existing `description` fields; Austin reviews them before the seed is merged.

### 4.2 One formula for readers and lawmakers

Today the reader's position and each lawmaker's score are computed from statements with `agree_direction` and `yea_means`. Replace both with the bill model:

- A vote's signed value is `+1` for yea, `−1` for nay, times the bill's `yea_direction`.
- **Lawmaker:** axis score = mean signed value over the mapped roll calls they voted on, times 100.
- **Reader:** axis score = mean signed value over their `yea`/`nay` answers on that axis, times 100. An axis needs at least two answered bills, as today.
- **Company:** unchanged: the dollar-weighted mean of its funded lawmakers' axis scores, at least three mapped recipients per axis, bootstrap SD cap.

Readers and lawmakers are now placed by literally the same function. Put it in one place (`rollcall.AxisScores(votes, bills)`) and call it for both.

**Migration of positions.** Company positions are recomputed from the new bill list (`ce politics positions`). Reader positions for v3 profiles keep using the old statement function, read from the frozen v3 seed (`seed/quiz_politics.v3.yaml`, a copy of today's file). Both produce positions on the same axes and sign convention, so v3 reports still place on the map.

### 4.3 Report and map evidence

For each of the reader's companies with a position, the report shows, per bill the reader answered: the share of that company's PAC dollars that went to lawmakers who voted yea. For example: "Example Co's PAC: 72% of dollars went to lawmakers who voted yes. You said yes." This is computed from `pac_candidate_flows` and `member_votes`; add `company_bill_votes (entity_id, bill_id, yea_usd, nay_usd, cycle_from, cycle_to)` to the politics worker so the report doesn't compute it per request.

The map copy from the alignment-map spec ("a company near you is one whose PAC money went to lawmakers who voted the way you answered") is now literally true and stays.

---

## 5. Data model and API

### 5.1 Profiles

New migration:

- `profiles.quiz_version smallint NOT NULL DEFAULT 3`. New profiles are `4`.
- `profiles.values_answers` keeps its JSON column; v4 keys are **issue codes**, values `0|1|2`.
- New `profiles.values_top jsonb` (array of up to three issue codes, or null).
- New `profiles.values_cases jsonb`: `{issue_code: case_id}` for the cases shown.
- `profiles.politics_answers` keeps its column; v4 keys are **bill IDs**, values `"yea"|"nay"|"unsure"`.
- `profiles.quiz_seed integer`.

v3 profiles are read with the v3 rules (0–4 answers × 0.25; statements). Nothing rewrites them. Editing a v3 profile opens it in the v4 quiz with products kept and answers empty, with a one-line note: "The quiz has changed since you took it, so your answers need redoing. Your products are kept."

### 5.2 Editing

Answers belong to issues and bills, not to products, so changing products never changes the questions.

- When an edited profile is opened, compare its answers with the currently available issues and bills. Newly available ones are unanswered and the Check screen shows "N new questions" with a link to each. Issues or bills that are no longer available keep their stored answers but are not shown or scored.
- PATCH sends only answers for currently available issues and bills, plus `replace_items` for products, as today.

### 5.3 API

| Endpoint | Change |
| --- | --- |
| `GET /v1/quiz?seed=` | Returns `modes`; `values.issues[]` (`issue_code`, `label`, `plain`, `rank`, `lists`, `case` with headline, status label, source URL, kind); `values.counts`; `politics.bills[]` (`id`, `title`, `plain`, `topic`, `axis`, `lists`); `politics.counts`; and `quiz_version: 4`. No `yea_direction` in the response (it isn't needed by the client and reads as a hint). |
| `POST /v1/profiles` | Accepts `quiz_version: 4`, `values_answers` keyed by issue code, `values_top`, `values_cases`, `politics_answers` keyed by bill ID, `quiz_seed`. Rejects unknown issue codes, unavailable issues, bill IDs not in the seed, and out-of-range values. |
| `PATCH /v1/profiles/{id}` | Same fields, partial update semantics unchanged. |
| `GET /v1/profiles/{id}/report` | New sections in section 6; `swaps` and `alternatives` removed. |

Update `api/openapi.yaml`, run `npm --prefix web run gen:api` and `check:api`.

---

## 6. Report

### 6.1 Evidence, not absence

A company has **evidence** on an issue when it (or a descendant rolled up to it) has at least one non-dismissed incident in the last 10 years on that issue, or a metric or rating row for it. Without evidence, the report shows **"No records found"** for that company and issue, never a score.

- The Values match for a company is computed only over issues where it has evidence and the reader's weight is above zero. If there are none, the company has no Values match.
- The overall Values match is the usage-weighted mean over companies that have one. Always show it with its base: "Based on 3 of your 9 products. We found no records for the other 6 in our sources."
- If fewer than two of the reader's products have a Values match, don't show an overall number at all. Show the per-company findings instead.
- Wherever "No records found" appears, a "What we checked" link opens a list of the sources for that issue (from `seed/issues.yaml` and the source registry).

This replaces the current behaviour, where a company with no incidents gets a high score that raises the reader's fit.

### 6.2 Sections, in order

1. **Who's behind your stuff.** Each product → its ownership chain → the ultimate parent. Products sharing a parent are grouped ("3 of your products are made by Example Co"). Unmatched inputs are listed at the end, as today.
2. **What you care about.** The reader's issues in weight order, as a simple list with "a lot / somewhat / not much", and the case each was introduced with. Olive panel (it's about the reader).
3. **What's on record for your companies.** For each parent with evidence on an issue the reader weights above zero: the issue, the count of records, the most serious record's one-line summary with status and source link, and the industry comparison where the score exists ("worse than 80% of food manufacturers"). Sorted by reader weight × usage. Parents with no evidence on any weighted issue are collapsed into one line: "No records found for 6 companies on the issues you care about."
4. **Where your values and your stuff disagree.** Template sentences, no LLM, from `config/narrative.yaml`. At most three. Example: "Wage theft bothers you a lot, and 2 of your 3 most-used products come from companies with wage-theft records." Only generated from issues with evidence. If nothing qualifies, this section says "Nothing stood out" rather than disappearing, so the reader knows it was checked.
5. **Politics** (Politics and Both modes, when the reader has a position): their position in words, the per-company closeness for placed companies, the per-bill breakdown from 4.3, and the map link. Companies without a position are listed as "Not enough political giving data". The values/politics balance panel stays for Both mode, applied to the companies that have both a Values match and a closeness.
6. **How this works.** Plain explanation of evidence, scores, the "no records" rule, and the date of the data (`as_of`).

**Removed:** swap cards, alternatives, and the alternatives lookup in report assembly. Keep the code path for category peers in place behind a config flag set to off, because spec v6 may make groceries and household peers viable later; don't delete it.

### 6.3 Profile map endpoint

`GET /v1/profiles/{id}/map` uses the v4 reader position for v4 profiles and the v3 position for v3 profiles. Nothing else changes.

---

## 7. Products step

- Category chips: show only top-level categories with at least one tagged entity (today: Groceries, Household and personal care). Read the counts from `GET /v1/categories`; don't hard-code them.
- Search, free text, usage choices, Check-screen candidate matching and the 100-item limit are unchanged.
- On the Check screen, each matched product shows its ultimate parent ("Made by Example Co"), so the reader sees the lineage before the report.

---

## 8. Frontend

- Values card: case block (headline, status label, source link) above the `plain` line and the three answer buttons. Desktop shows one issue per card in a vertical list (as question sections render today); mobile shows one card per screen with the fixed footer (spec v5).
- Top-three screen: a checklist of the reader's "a lot" issues, max three selected, with the skip button. Only shown when the condition in 3.5 holds.
- Bill card: title, `plain` text, topic chip, and three buttons: Yes / No / Not sure. No axis labels on the card.
- Before the first bill, one intro line: "These are real votes in Congress. We'll compare your answers with how lawmakers funded by your companies voted."
- Check screen "Your answers": issues with their answer, bills with their answer, links back to each.
- Keep every existing `data-testid` that still applies; add `quiz-case`, `quiz-issue-answer`, `quiz-top3`, `quiz-bill`, `quiz-bill-answer`, `report-no-records`, `report-on-record`, `report-gap`.

---

## 9. Open questions for Austin

1. **Employee giving.** 611 companies have a two-axis employee-giving position, versus 453 with a PAC position. Should a company with no PAC position fall back to its employee position (labelled as such), or stay unplaced? This spec assumes PAC only.
2. **Metric-only evidence.** Tax (cash tax rate), climate and supply-chain abuse rest mostly on metrics, and fraud partly on CFPB complaint counts. Should metrics count as evidence for the gate and the report? This spec assumes yes, with metrics labelled as metrics, not violations. If no, set `include_metric_only_issues: false`.
3. **Omnibus bills.** Some of the best-mapped votes are omnibus bills (the Inflation Reduction Act covers taxes, drug prices and climate). A reader may support one part and oppose another. Keep them with a careful `plain` summary, or limit the quiz to single-subject votes even if that leaves fewer bills?
4. **Writing the case pool.** Nine issues × 3–5 cases is 27–45 cases to verify by hand. Is that a workload you want, or should launch use one case per issue and grow from there?

---

## 10. Order of work

1. `config/quiz.yaml`, `quiz_issue_availability`, and the nightly gate job.
2. `seed/quiz_issues.yaml`, `seed/quiz_cases.yaml` (shape tests), `ce quiz cases suggest` and `ce quiz cases check`. Austin writes and verifies the first cases.
3. `seed/quiz_bills.yaml`, the shared `AxisScores` function, recomputed company positions, `company_bill_votes`. Freeze the v3 seed.
4. Profile migration, API changes, OpenAPI regeneration.
5. Report changes (evidence rule first, then sections, then removal of swaps).
6. Frontend: step order, values cards, top three, bill cards, Check, report.
7. Tests and copy pass.

## 11. Verification

```sh
go test ./internal/seed ./internal/score ./internal/report ./internal/api ./internal/sources/rollcall
ce coverage consumer && ce quiz gate --dry-run     # prints which issues pass and why
ce quiz cases check
npm --prefix web run check
npm --prefix web run test:e2e
```

Tests to add or update:

- **Gate:** an issue just under each threshold is unavailable; an issue with no active case is unavailable; an empty availability table falls back to the last good result.
- **Cases:** a case pointing at a dismissed incident, an allegation, an 11-year-old incident, or an unverified case is never served; the same seed returns the same cases.
- **Weights:** four "a lot" answers trigger the top-three screen; skipping it leaves all at 1.0; picking gives 1.0 and 0.75.
- **Politics:** a reader and a lawmaker with identical votes get identical axis scores; an all-yes reader on Short does not land at a pole; `unsure` contributes nothing; a reader with one answered bill on an axis has no position on it.
- **Report:** a product whose company has no evidence shows "No records found" and does not change the overall match; the overall number is hidden below two matched products; "Nothing stood out" appears when no gap sentence qualifies; no swap or alternative appears anywhere.
- **Legacy:** a v3 profile still renders its report and map position; opening it for editing keeps products and clears answers with the note.
- **Edit:** a profile created before an issue became available shows it as a new question; a profile with an answer for a now-unavailable issue keeps the stored value but doesn't use it.
- **Mobile:** the 390 px flow covers stuff → values → top three → bills → check, with Back and browser history.
