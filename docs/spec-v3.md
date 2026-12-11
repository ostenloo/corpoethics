# Corpoethics v2 — quiz and UI redesign spec

Dec 9, 2026 · @Austin

## Overview

This spec replaces the quiz, report and home page in `docs/spec-v2.md` Workstream C with a redesigned flow: values questions and political questions, three quiz lengths, an alignment map that places the user and companies on one shared scale, and a retro 70s print visual style. Backend scoring, ingest and the incident model are unchanged except where section "Backend changes" says so.

**Source of truth for layout and copy:** the Corpoethics v2 UI mockups design canvas (artboards Intro, Main, Politics, Products, Check, Done, Report, Alignment, Search, Entity, About, Sources). Where this spec and a mockup disagree, this spec wins. All companies, brands and numbers in the mockups are invented sample data.

**Stack:** SvelteKit frontend in `web/`, Go API, Postgres, as in spec v2. Types are generated from `api/openapi.yaml`.

**What changed from spec v2**

- The quiz no longer asks users to pick issue groups and then rate them. It asks one question per issue, each on a fixed list.
- Dealbreakers are removed everywhere: no toggle in the quiz, no callout in the report, no `dealbreakers` in new profiles.
- The optional "which party do you oppose" step is replaced by a political questions step. Political results come from roll-call votes, not party labels. No political self-description is collected.
- Questions appear only for issues with live data. No data-strength badges anywhere in the quiz.
- Issues without enough data are omitted from every score list (report, company page). No "not enough data" rows.
- New page: the alignment map at `/r/{id}/map`.
- Desktop-first web layout (content max width 1120px) that still works at 390px wide.

**Non-goals:** accounts, saving answers server-side before submit, a left/right label for anyone, LLM-written report text, new incident sources (beyond the roll-call ingest below).

## Visual design system

Every page uses one retro 70s print theme. Put these tokens in `web/src/lib/theme.css` as CSS custom properties and use nothing else for color.

| Token | Value | Use |
| --- | --- | --- |
| `--paper` | #F3E9D2 | Page background |
| `--card` | #FBF4E4 | Cards, inputs, panels |
| `--ink` | #3B2A1E | Body text, borders, selected controls |
| `--ink-2` | #5A4636 | Secondary text |
| `--muted` | #6E5A48 | Labels, captions (≥ 4.5:1 on paper) |
| `--line` | #D9C4A0 | Soft dividers |
| `--fill` | #EADBBE | Subtle fills, pills |
| `--control` | #8C735A | Unselected control outlines |
| `--orange` | #B04E17 | Primary buttons, eyebrows, warnings, low scores |
| `--orange-2` | #D2691E | Stripe, current quiz step |
| `--mustard` | #E0A526 | Offset shadows, stripe, logo sun |
| `--mustard-soft` | #EBCB7A | Callout panels |
| `--olive` | #5E6B22 | Good scores |
| `--blue` | #006FA6 | Chart: suggested alternatives only |

**Type.** Headings: Fraunces (Google Fonts, axes `opsz,wght,SOFT,WONK`), weight 800, `font-variation-settings: 'SOFT' 100, 'WONK' 1`, letter-spacing −0.8px. Body and UI: Inter 400/500/600. Page h1 40px; hero h1 56–60px.

**Signature details**

- Header: 3px ink bottom border with two stripes under it (`box-shadow: 0 6px 0 var(--mustard), 0 12px 0 var(--orange-2)`).
- Logo: inline SVG sunset badge (mustard circle, three horizontal stripes clipped to it, ink outline) beside the wordmark "corpoethics" in Fraunces.
- Paper texture on the page root: `radial-gradient(rgba(59,42,30,0.08) 1px, transparent 1.3px)` at 7px × 7px.
- Primary button: orange pill, 2px ink border, `box-shadow: 3px 3px 0 var(--ink)`, cream text #FFF6E6. Secondary: cream pill, 2px ink border.
- Feature cards: 2px ink border, 16–20px radius, `box-shadow: 4px 4px 0 var(--mustard)`.
- Hero headlines on the home page and quiz intro only: `text-shadow: 3px 3px 0 var(--mustard)`. No shadow on other headings.
- Selected answer buttons fill with ink and cream text. Answer buttons are pills; Skip has a dashed border and sits slightly apart.

**Accessibility.** Touch targets ≥ 44px. Text contrast ≥ 4.5:1. Real `<button>`, `<a>`, `<input>`, `<label>`. Every chart has a text equivalent. Colors that must be told apart also differ in shape (chart dots: circle vs diamond).

## Quiz flow

The quiz is one SvelteKit route, `/quiz`, with a client-side step machine. All answers live in client state (and `sessionStorage`, so a reload keeps them) until submit; nothing is sent before the final step.

**Step 0: Start** (`/quiz`). Two choices, both required, shown together in one card:

- *What do you want to compare?* Values / Politics / Values and politics (default: both).
- *How long?* Short / Medium / Long (default: Medium). Each option shows its question count and an estimate: minutes = max(2, round(count / 5) + 2).

| Length | Values questions | Political questions | Both |
| --- | --- | --- | --- |
| Short | 5 | 6 | 11 |
| Medium | 8 | 12 | 20 |
| Long | 10 | 20 | 30 |

Length is chosen only here. The question pages show it read-only ("Medium quiz · 6 of 8 answered") and have no length switch.

**Steps after start** (the progress bar lists only the steps the chosen mode includes):

1. **Values** (skipped in Politics mode): the values question list.
2. **Politics** (skipped in Values mode): the political statement list.
3. **Your stuff**: brand search, category browsing, usage frequency per item (Daily / Weekly / Monthly / Rarely), unmatched items kept and flagged. Unchanged from spec v2 except layout.
4. **Check**: confirm ownership matches, pick between ambiguous candidates, and a summary of answers with "Edit" links back to each step.
5. **Done**: "Saved on this device", "Copy share link" and "Copy private edit link" (see Saving and editing reports), the 12-month retention note, and "Open my report".

**Rules**

- Every question needs an answer before Continue is enabled. "Not at all" (values) and "Skip" (politics) count as answers. The footer shows how many are left ("2 left to answer") beside a disabled Continue.
- Back and Continue sit in a footer bar under each step. Back returns to the previous included step with answers intact.
- Submit is `POST /v1/profiles` on leaving Check (see Backend changes), then redirect to Done with the new id.
- Layout: content max width 1120px, two columns where the mockups show them, single column under 720px.

## Values questions

The values step shows one row per question under the stem "How much does it matter to you if a company…". Each row has the question, its category in small text, and five labeled pill buttons: Not at all, A little, Somewhat, A lot, Top priority. There are no numbers on the scale. Rows are a plain list with divider lines, not individual cards. No data-strength badges.

The lists are fixed and live in `seed/quiz_values.yaml`. A question appears only if its issue code has `coverage: good` in `ce coverage` today.

| # | Question (…) | Category | Issue code | Short | Medium | Long |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | sells unsafe food, drugs, cars or other products? | Consumers | `consumer.product_safety` | ✓ | ✓ | ✓ |
| 2 | pollutes the air or water, or mishandles hazardous waste? | Environment | `env.pollution` | ✓ | ✓ | ✓ |
| 3 | deceives or defrauds its customers? | Consumers | `consumer.fraud_deception` | ✓ | ✓ | ✓ |
| 4 | puts its workers in unsafe conditions? | Labor | `labor.worker_safety` | ✓ | ✓ | ✓ |
| 5 | bribes officials or pays kickbacks? | Business ethics | `gov.bribery_corruption` | ✓ | ✓ | ✓ |
| 6 | fixes prices or illegally shuts out competitors? | Business ethics | `gov.antitrust` |  | ✓ | ✓ |
| 7 | breaks sanctions or deals with sanctioned regimes? | Human rights | `hr.conflict_sanctions` |  | ✓ | ✓ |
| 8 | evades taxes or uses abusive tax schemes? | Business ethics | `gov.tax_avoidance` |  | ✓ | ✓ |
| 9 | cooks its books or misleads investors? | Business ethics | `gov.securities_fraud` |  |  | ✓ |
| 10 | destroys forests or harms protected species? | Environment | `env.deforestation_biodiversity` |  |  | ✓ |

**Waiting for data** (add each when its source reaches `coverage: good`): wage theft (`labor.wage_theft`, WHD), child and forced labor (`labor.forced_child_labor`, WHD), greenhouse gases (`env.climate`, GHGRP), union-busting (`labor.union_busting`, NLRB). Adding one is a YAML edit plus a list placement; no code change.

**Scoring.** The answers Not at all, A little, Somewhat, A lot and Top priority map to `issue_weights[code]` = 0, 0.25, 0.5, 0.75 and 1. Issues not asked = 0. This feeds the existing v2 scoring unchanged.

## Political questions

The politics step shows one row per statement with five scale buttons (Strongly disagree, Disagree, Neutral, Agree, Strongly agree) and a separate **Skip** button set slightly apart with a dashed border. Neutral is a real answer at the center of the scale; Skip leaves the statement out of the user's position entirely. Each statement belongs to one axis. Lists are fixed in `seed/quiz_politics.yaml`, and every length has half its statements leaning each way, so agreeing with everything does not land on one side.

**Axes** (never labeled left/right in the UI):

> **Superseded 2026-12-11 by `docs/spec-v4.md` §3A (D8):** both axes were reoriented so
> that positive means *more* government. The two lines below describe the old
> orientation and are kept only as a record.

- **Economy** (x): −100 = *More active government*, +100 = *More market-led*.
- **Personal choices** (y): +100 = *Fewer government rules on personal choices*, −100 = *More government rules on personal choices*.

Every statement sits on one of these two axes; there are no unplotted statements.

**Balance rules** (enforced by the loader test): in every list, on each axis, the number of statements whose agree direction is + and − differs by at most 1, so a user who agrees with everything is not pushed to one side. Separately, the partisan lean of the wording is split evenly in every list (reviewed by a person; recorded as `lean: a|b` in the seed so the test can count it).

| # | Statement | Axis | Agree moves toward | Lists |
| --- | --- | --- | --- | --- |
| 1 | Corporate tax rates should stay low to encourage investment. | Economy | Market-led (+) | S M L |
| 2 | The federal minimum wage should be raised. | Economy | Active government (−) | S M L |
| 3 | Health insurance should be left mostly to the private market. | Economy | Market-led (+) | S M L |
| 4 | Abortion should be legal in most cases. | Personal choices | Fewer rules (+) | S M L |
| 5 | All gun purchases should require a background check. | Personal choices | More rules (−) | S M L |
| 6 | Marijuana should stay illegal under federal law. | Personal choices | More rules (−) | S M L |
| 7 | The government should negotiate or cap prescription drug prices. | Economy | Active government (−) | M L |
| 8 | Federal regulations on businesses should be reduced. | Economy | Market-led (+) | M L |
| 9 | The government should do more to cut greenhouse-gas emissions, even if energy costs go up. | Economy | Active government (−) | M L |
| 10 | The U.S. should expand oil and gas drilling. | Economy | Market-led (+) | M L |
| 11 | Tariffs on imported goods should be raised to protect U.S. industry. | Economy | Active government (−) | M L |
| 12 | Same-sex marriage should be protected by federal law. | Personal choices | Fewer rules (+) | M L |
| 13 | It should be easier for workers to form unions. | Economy | Active government (−) | L |
| 14 | Large tech companies should face stricter rules, or be broken up. | Economy | Active government (−) | L |
| 15 | Federal spending should be cut to reduce the deficit. | Economy | Market-led (+) | L |
| 16 | AI development should be more strictly regulated. | Economy | Active government (−) | L |
| 17 | The government should not cancel student loan debt. | Economy | Market-led (+) | L |
| 18 | Income taxes on high earners should be cut. | Economy | Market-led (+) | L |
| 19 | People should be able to carry a concealed handgun without a permit. | Personal choices | Fewer rules (+) | L |
| 20 | Assault-style weapons should be banned. | Personal choices | More rules (−) | L |

Check against the balance rules: Short has economy 2+/1− and personal choices 1+/2−; Medium has 4+/4− and 2+/2−; Long has 7+/7− and 3+/3−. The partisan lean of the wording splits 3/3, 6/6 and 10/10.

The "Agree moves toward" column is a proposal for review before launch, statement by statement. Tariffs, AI regulation and big-tech rules in particular need a deliberate call, and any statement without a clean recorded vote is swapped for one that has one, keeping the balance rules.

**Scoring the user.** Map answers to −2, −1, 0, +1, +2 (Skip = left out). Multiply by the statement's direction (+1 when agreeing moves toward the axis's + end, −1 otherwise). The user's position on an axis = 50 × mean of the signed answers on that axis, giving −100…100. The user is placed on an axis only with **at least 2 non-skipped answers** on it; otherwise the map shows "Answer at least 2 questions on this topic to be placed" for that axis.

**Data dependency.** Each statement maps to 1–3 recorded congressional roll-call votes in `seed/quiz_politics.yaml` (`votes: [{congress, chamber, roll, yea_means: agree|disagree}]`). A statement with no mapped vote is not shown. Until the roll-call ingest (Backend changes) is live, the Politics mode is hidden on the Start page.

## Report and alignment map

### Report (`/r/{id}`)

This replaces spec v2 C.3. Summary of what's different:

- No dealbreaker callout.
- "Your values vs. your stuff" bars list only issues the user weighted above 0 **and** that have `coverage` other than `none` for at least one of their companies. Everything else is left out, with no "not enough data" rows or sentences.
- Header links: "Alignment map" (to `/r/{id}/map`, shown only when the profile has political answers), "How scores work", "Edit answers" (only when this browser holds the edit key), "Copy share link".
- Product cards show the ownership chain and top incidents only; alternatives move to the Best swaps section.

**Report layout (top to bottom):** summary bullets (template text) beside an **Overall fit** card showing fit, values match and political closeness, each usage-weighted (Daily 4, Weekly 3, Monthly 2, Rarely 1); the **balance control**; **Best swaps for you**; "Your values vs. your stuff" bars; "What's behind your products" (ownership chain + top incidents); methods. There is no data-coverage meter and no dealbreaker callout.

**Fit score.** Political closeness = max(0, 100 − distance), with distance in map points. Fit = (1 − p) × values match + p × political closeness. The user sets p with a five-step control titled "Balance values and politics" (All values 0, Mostly values 0.25, Even 0.5, Mostly politics 0.75, All politics 1); the default is Even. The wording stays symmetric so neither side reads as the default or the add-on. The formula is printed beside the control, and changing p switches the page to the server's precomputed results for that step (see Report generation). Values mode fixes p = 0 and hides the control and political numbers; Politics mode fixes p = 1 and hides values numbers.

**Best swaps.** One card per product: the current owner ("Now": fit plus its values and politics parts) → the alternative with the highest fit, with a gain pill. When no alternative beats the owner, the card says "Keep it: \<owner> already fits you better than its alternatives." Other alternatives are listed under it with their fit. Cards sort by gain × usage weight, descending. Store p on the profile (`fit_politics_weight`) so the shared link reopens with the same balance.

### Alignment map (`/r/{id}/map`)

One card with two sections side by side: the chart (left, flexible) and the "Closest to you" list (right, about 300px). The list section is exactly the chart section's height and scrolls inside itself. Under 720px the list moves below the chart.

**Chart**

- A perfect square plot (`aspect-ratio: 1`), both axes −100 to 100, gridlines every 50, darker center lines at 0. Ticks at −100, 0, 100.
- Axis end labels with examples: top *Fewer government rules on personal choices* (e.g. abortion access, legal marijuana, fewer gun restrictions); bottom *More government rules on personal choices* (e.g. abortion limits, drug bans, gun background checks); left *More active government* (e.g. higher corporate taxes, more regulation, a higher minimum wage, easier unionizing); right *More market-led* (e.g. lower corporate taxes, less regulation, wages set by the market).
- Marks: the user is a target icon labeled "You"; companies behind the user's products are orange (#B04E17) circles; suggested alternatives are blue (#006FA6) diamonds. Every mark has a direct text label; labels flip to the left side for x > 40.
- Hover or keyboard focus on a mark shows a tooltip: name, what it is ("Owns Morningside Coffee" or "Alternative to StreamBox"), Economy and Personal choices positions, points from you, and values match %. It also draws a dashed ink line between that company and its linked companies (owner ↔ its alternatives). No lines are drawn otherwise.
- Each mark is a `<button>` with an `aria-label` carrying the same facts.
- No caption text under the chart.

**Closest to you**

- A "Products: All ▾" dropdown. It opens a checklist (All products + one row per product), applies on each tick, has no Done button, and closes on a second click of the button or when the pointer leaves the menu. Multiple products can be selected. The button label reads All, the single product's name, or "N of M".
- The selected products' companies (owner + alternatives) are the only marks on the chart and the only rows in the list.
- Each row: rank number, company name on one line (ellipsis when long), distance in a pill on the right ("17 pts"), and below it the mark shape plus "Swap for \<product>" or "Makes your \<product>". Hovering a row highlights it and triggers the same tooltip and lines as hovering the mark.

**Math**

- Distance = Euclidean distance between user and company on the two axes, rounded to whole points. Sort ascending.
- Company position on an axis = PAC-dollar-weighted mean, over the company's recipients in the current and previous cycle, of each recipient's signed vote score on that axis's mapped roll calls (yea/nay mapped through `yea_means` and the statement direction, ±100). Recipients with no mapped votes are excluded; a company whose position is too uncertain (see Placement threshold in Backend changes) gets no dot and the list shows it last as "Not enough political money to place".
- Values match % comes from the existing v2 personal score and is shown only in the tooltip.

**Known limit.** Members of Congress vote along party lines, so company dots will cluster along a diagonal. That is expected; do not stretch or normalize the axes to spread them out.

## Report generation

The report is computed in Go at request time from precomputed scores, deterministically and with no LLM. This section replaces spec v2 Workstream D (D.1–D.4) and the ranking rule in spec v1 §6.8. Spec v1 §6.1–§6.7 (taxonomy, severity, formulas, coverage, roll-up, ratings, personal score) still apply. Code: `internal/report` (new, computation) and `internal/narrative` (rewritten, text).

### Pipeline for `GET /v1/profiles/{id}/report`

1. **Load** the profile: mode, length, values answers, politics answers, items with usage, and `fit_politics_weight` p (default 0.5).
2. **Issue weights.** Values answers map to w = 0, 0.25, 0.5, 0.75, 1 per issue code. Issues not asked get w = 0.
3. **Resolve items** to entities and to their ultimate controlling parent (spec v1 §6.5). Unmatched items are excluded from every number and listed separately.
4. **Values match** per company (owners and alternatives) = the spec v1 §6.7 personal score with these weights, using the company's group score, over issues with coverage ≠ `none` for that company. If none of the user's weighted issues has coverage for it, values match is `null`.
5. **User political position** per axis, as in Political questions. An axis with fewer than 2 non-skipped answers has no position.
6. **Company political position** per axis from `company_political_positions` (nightly; see Backend changes). Companies that fail the placement threshold have none.
7. **Political closeness** = max(0, 100 − d), where d is the Euclidean distance over the axes on which both the user and the company have a position. If they share no axis, closeness is `null`.
8. **Fit** for each balance step p ∈ {0, 0.25, 0.5, 0.75, 1}: fit = (1 − p) × values + p × closeness, rounded. If one input is `null`, fit = the other and `fit_basis` is `values` or `politics`; if both are `null`, fit is `null` and the company is listed without a score. Values mode uses p = 0 only; Politics mode uses p = 1 only.
9. **Usage weights**: Daily 4, Weekly 3, Monthly 2, Rarely 1. Overall values match, closeness and fit are usage-weighted means over items whose owner has a non-null value.
10. **Alternatives** per item: candidates from spec v1 §6.8 (shares a category code, different ultimate parent, coverage ≠ `none` on ≥ 70% of the user's weighted issues) but **without** the "beats by ≥ 10" filter. In Politics mode, candidates also need a political position. Keep the 5 candidates with the highest values match as the pool.
11. **Best swap** per item and balance step: the pool candidate with the highest fit (ties: higher values match, then name). It is a **swap** when fit(best) − fit(owner) ≥ `SWAP_MIN_GAIN` (default 5); otherwise the card is **keep**. Cards sort by gain × usage weight, descending, keep cards last.
12. **Issue bars**: for each issue with w > 0 that has coverage ≠ `none` for at least one of the user's companies, the usage-weighted mean of those companies' issue scores. Other issues are omitted.
13. **Parent concentration**: usage-weighted share per ultimate parent (unchanged from spec v2 D.4).
14. **Precompute all five balance steps** and return them under `by_balance`. The page switches between them when the user changes the balance; the client never recomputes scores or text.

### Summary sentences (narrative version 3)

The summary is a list of up to 5 bullets, at most 120 words in all, generated separately for each balance step. Each bullet is included only when its condition holds, in this order, and carries `refs` to the payload fields it uses.

| # | Condition | Template (example) |
| --- | --- | --- |
| 1 | At least one swap card | "Your best swap: {product}, from {owner} ({fit\_now}) to {alternative} ({fit\_alt})." |
| 2 | At least one keep card | "{product list} already {fits/fit} you better than {its/their} alternatives." |
| 3 | Mode includes Values, and some issue bar < 50 | "On values, your biggest gap is {issue}: {k} of your {m} products come from companies with {count} {issue} cases since {year}." |
| 4 | Mode includes Politics, and the user has a position | "Politically, the closest company behind your products is {name} ({d} points away) and the farthest is {name} ({d} points away)." |
| 5 | ≥ 3 matched products | "{share}% of what you use most goes to {n} parent companies: {list}." |

An unmatched-items line ("We couldn't match {list} to a company yet.") is shown under the product cards, not in the summary.

**Rules:** no adjectives about the user and no moral verdicts; never name a political party, never say left or right; never mention dealbreakers, data coverage or "not enough data". The v2 profile type and alignment band ("Earth Keeper · Mixed alignment") are **dropped**: remove them from `config/narrative.yaml` and the payload. The v2 dealbreaker, coverage and party-money sentences are deleted. Status phrases for incidents (spec v2 D.2) are kept for incident chips. Bump `narrative_version` to 3.

### Missing-data rules

| Situation | Behavior |
| --- | --- |
| Company has no political position | Fit = values only; its swap card shows "values only" under the fit; on the map it is listed last as "Not enough political money to place" |
| Company has no values match | Fit = politics only; card shows "politics only" |
| User has no position on either axis (every statement skipped, or under 2 per axis) | Report behaves as Values mode: no balance control, no map link; Done and report say "Answer at least 2 questions on a topic to see political results" with a link to edit answers |
| No candidate alternatives for an item | Card shows "No alternatives found for {category} yet" and counts as neither swap nor keep |
| Item unmatched | Excluded from all numbers; listed under product cards |
| Every item unmatched | Report shows only the unmatched list and a link to edit answers |

### Report payload (abridged)

```json
{
  "profile_id": "…", "mode": "both", "length": "medium", "updated_at": "…",
  "scoring_version": "2026.12.3", "narrative_version": 3,
  "balance": 0.5,
  "you": { "economy": -22, "choices": 34 },
  "issue_bars": [{ "issue": "env.pollution", "label": "Pollution", "score": 34 }],
  "parent_concentration": [{ "entity_id": "…", "name": "Halvard Group", "share": 0.31 }],
  "products": [{ "item_id": "…", "label": "Morningside Coffee", "usage": "daily",
    "lineage": ["…"], "incidents": ["…"],
    "owner": { "entity_id": "…", "values": 41, "closeness": 14, "economy": 38, "choices": -28 },
    "candidates": [{ "entity_id": "…", "name": "Field & Fern Roasters", "values": 87, "closeness": 83 }] }],
  "unmatched": ["Juno Mart"],
  "by_balance": {
    "50": {
      "overall": { "fit": 44, "values": 51, "closeness": 36 },
      "swaps": [{ "item_id": "…", "kind": "swap", "owner_fit": 28, "best": "…", "best_fit": 85,
                   "gain": 57, "fit_basis": "both", "others": [{ "entity_id": "…", "fit": 60 }] }],
      "summary": [{ "text": "Your best swap: …", "refs": ["by_balance.50.swaps[0]"] }]
    }
  },
  "attribution": ["…"]
}
```

`by_balance` holds keys `0`, `25`, `50`, `75`, `100` (Both mode), only `0` (Values mode) or only `100` (Politics mode). `GET /v1/profiles/{id}/map` reuses the same owner and candidate values, so the map and report always agree.

### Tests and budget

- Golden JSON snapshots for 10 fixture profiles: Values-only, Politics-only, Both, all keep, one item with no alternatives, a company with no PAC money, a user who skipped every political statement, a user placed on one axis only, all items unmatched, and a 30-item profile.
- Unit tests: each summary template's condition and wording; the 120-word cap; every `refs` path resolves in the payload; fit at p = 0 equals values match and at p = 1 equals closeness.
- The report response, including all five balance steps, stays under 300 ms on `fedora` for a 30-item profile.

## Home, company and other pages

### Home and search (`/`)

Top to bottom:

1. **Hero**, two columns. Left: eyebrow "Free · No account · Public records", h1 "Know who's behind the brands you buy.", one-line lead, a large search input with a Search button and live typeahead results under it (`GET /v1/search`; kind pill Company/Brand, name, one-line ownership hint), then "Try:" suggestion pills. Right: an ownership-chain card.
2. **Ownership-chain card (animated, rotating)**: shows one featured brand's chain at a time and rotates through a short list. - **Which brands:** `GET /v1/featured_chains` returns up to 10, rebuilt nightly. A brand qualifies only if its chain to the ultimate parent has at least 2 levels, every edge is agreed by at least 2 sources (or is in a reviewed golden-set entry), nothing in it is flagged as a conflict, and the ultimate parent has at least 1 incident. Prefer well-known brands whose parent has a different name (the surprise is the point): rank by the parent's brand count, then incident count. Each entry carries the lineage, role labels and the parent's incident count. - **Animation per brand:** the boxes build top-down (brand, then each owner), each fading and sliding up 12px over 300ms with a 150ms stagger. The arrow and "made by" / "owned by" label draw between boxes, and the incident callout pops in last. Hold the finished chain for 6 seconds, then cross-fade (300ms) to the next brand. - **Controls:** small dot indicators plus previous and next buttons under the card. Rotation pauses on hover, on keyboard focus inside the card, and when the tab is hidden. Each box links to its entity page. - **Reduced motion:** with `prefers-reduced-motion: reduce`, there is no animation or auto-rotation; the card shows the first chain, and the user steps with previous and next. - **Accessibility:** the card is a region labelled "Example ownership chains". It announces the brand name politely on manual change only, never on auto-rotation. - **Empty:** if no brand qualifies, the card is hidden and the hero becomes one column.
3. **How it works**: three numbered cards (search a brand, see who owns it, check the record).
4. **Built on public records**: pills for each source currently `ok` in `GET /v1/meta/sources`, plus "All sources →". Generated, not hard-coded.
5. **Quiz banner**: mustard panel with the sunset illustration, "How do your everyday brands stack up?" and "Take the quiz".
6. **Footer**: "corpoethics is free and non-commercial. Scores come only from public records." plus How scores work and Sources.

### Company page (`/e/{id}`)

Redesigned; this replaces spec v2 C.4. Mockup: "Company explorer" on the canvas. One scrolling page at the full 1120px content width (no narrow column), top to bottom:

1. **Header.** A line above the name shows where the company sits: "Top of its ownership chain", or for a subsidiary a breadcrumb of links up to the ultimate parent; minority stakes are shown here as "Partly owned by X (22%, not counted)". Then the name, a one-line fact row (industry, public/private and ticker, brand and subsidiary counts) and two buttons: "Compare with my values" (only when the browser has a saved report; opens that report filtered to this company) and "Copy link".
2. **Four summary tiles:** incidents in the last 10 years (whole group), total penalties on record, most common issue (with where most of them come from), most recent incident (date and one-line title).
3. **Jump links** to the sections below, in page order: What it owns, Record by issue, Incidents, Political spending.
4. **What it owns** (first section). One full-width card, "Companies in the group": every company in the group, the parent itself included, in two columns, each with a one-line description (what it does, brand count, acquisition year if recent), a bar and its incident count in the last 10 years, sorted by count. Clicking one filters the incident list. The list scrolls inside a box at most 340px tall (keyboard-focusable, overscroll contained), with a line under it giving the company count. No brand tiles; brands are reached through search.
5. **Record by issue.** One card per issue that has `coverage` other than `none` and at least one incident, sorted by incident count. Each card: issue name, incident count, score 0–100 with a plain verdict (under 40 "Worse than most", 40–59 "About average", 60+ "Better than most", colored orange, ink, olive), and a 10-bar chart of incidents per year. Clicking a card filters the incident list (pressed state; click again to clear). Covered issues with zero incidents are listed in one dashed line under the grid ("No incidents on record: …"), with the note that a blank means nothing was found. Issues with no coverage do not appear at all.
6. **Incidents.** Active filters show as removable dark chips (issue, company). Two segmented controls: Last 10 years / All years, and Newest / Biggest penalty. A result line says "N of M shown". A **Collapse / Expand** button beside it hides or shows the whole list (`aria-expanded`); picking an issue or company anywhere expands it again. The list sits in a box at most 720px tall that scrolls on its own (keyboard-focusable, `overscroll-behavior: contain`) and loads 20 more as the reader nears its end; no numbered pages and no "show more" button. Newest groups rows under year headers with counts; each year header is a button that collapses that year and sticks to the top of the box while its rows scroll. Biggest penalty drops the year headers. Each row: month, issue tag, plain-language title, one-line detail, the company in the group it happened at (a chip that filters to that company), agency, source link, status chip and penalty ("No fine listed" when there is none). Rows from the same company, issue and incident type collapse into the newest one with "+N similar at X", which expands in place.
7. **Political spending** (party split bar, totals, lobbying, link to the alignment map) and **Other public data** (GHGRP emissions and similar context, labeled "Not part of any score").
8. Footer: report an error, how scores work, sources, data updated date.

Titles: raw source titles ("EPA enforcement: HAYSTACK MINES SITE BNSF … EE/CA AOC") are rewritten by template into short plain titles ("Cleanup order at a former mine site"), with the raw title kept in the detail on expand. Incidents must be categorized correctly; a wildfire damages verdict is not product safety. The lineage view must still handle any depth and show conflict flags and minority stakes as in spec v1.

### How scores work (`/about`)

One readable column (max width 640px), in this order:

1. Lead: we trace each brand to its owner, collect public enforcement records, and turn them into scores you can check line by line.
2. Callout, "We only score what we can show": if no public records cover an issue, we don't ask about it or score it; it appears once a source arrives.
3. **Who owns what**: SEC subsidiary filings, Wikidata, Open Food Facts, in that order of trust; conflicts reviewed by a person; minority stakes and index funds don't count.
4. **What counts as an incident**: public records only, each linked; severity 1–5 table (unchanged from spec v1).
5. **Outcome and age matter**: conviction > settlement > charge > allegation; dismissed shown, never counted; five-year half-life.
6. **Fair comparisons**: size adjustment, industry peers, reduced weight for pre-acquisition incidents.
7. **Your values match**: answers from Not at all to Top priority set each issue's weight; usage frequency sets each product's weight; result is 0–100.
8. **Where you stand politically**: the two axes; your position from your answers; a company's from the votes of the lawmakers it funds, weighted by dollars; closeness = 100 − distance; no left/right labels, neither end is better.
9. **Fit and swaps**: fit blends values match and political closeness at the balance chosen on the report; swaps are ranked by fit, so the balance can change the advice.
10. **Limits and corrections**: strongest for US companies and federal records; uncovered issues are named (wage theft, climate, privacy, animal welfare); political positions reflect money, not statements, and cluster because lawmakers vote along party lines; "Report an error" on every page; link to `/sources`.

The About page never mentions dealbreakers, data coverage percentages or "not enough data". Update its uncovered-issues list whenever a new source reaches `coverage: good`.

### Sources (`/sources`)

Restyle only.

### No admin page

There is no `/admin` page in this redesign. The review queue stays in the CLI (`ce review`) and the existing admin API routes stay as they are, unused by the frontend.

## Saving and editing reports

Reports stay account-free, but each browser remembers the reports made on it, and the person who made a report can edit their answers without retaking the quiz.

### Two links per report

- **Share link** `/r/{id}`: view-only. This is what "Copy link" copies. Anyone with it sees the report but cannot change it.
- **Edit key**: a random 32-byte secret returned once by `POST /v1/profiles` as `edit_token`. The server stores only its SHA-256 hash. The key lives in the creating browser's storage and in a **private edit link** `/r/{id}#edit=<token>`. The token sits in the URL fragment, so it is never sent to the server or written to logs.

### Saved on this device

- On submit, store `{id, edit_token, created_at, updated_at, mode, length, label}` in `localStorage` under `corpoethics.reports` (newest first, at most 20). `label` defaults to the date plus the first two product names ("Dec 9 · Morningside Coffee, Lumen X2") and can be renamed.
- Opening a private edit link on another browser saves the report there too, then strips the fragment from the address bar.
- Header: when any reports are saved, show **Your reports** with a count badge in the nav. It opens a popover (mockup: "Your reports menu"): title "Your reports" with "Saved on this device", one row per report (label, mode and date; the row opens the report), a pencil button to rename and a trash button to remove from this device, and "Take a new quiz" at the bottom. Rename turns the row into an input with two round icon buttons: a check (filled orange) saves, an x cancels; Enter saves, Escape cancels, and an empty name keeps the old one. Remove asks inline ("Remove X from this device? Anyone with its link can still open it." with Remove and Keep it) before taking the entry out. Focus returns to the trigger when the popover closes.
- Home page: when reports are saved, show a "Your reports" strip above "How it works" with the latest three.
- Done page: say "Saved on this device" and offer two buttons, "Copy share link" and "Copy private edit link", explaining that the edit link is the only way to edit from another device.
- If storage is unavailable (private browsing, blocked storage), everything still works; the Done page shows the private edit link prominently and says it was not saved.
- "Forget on this device" removes the local entry only. "Delete my report" on the report (edit key required) deletes it on the server and removes the local entry.

### Editing answers

- "Edit answers" appears on the report only when this browser holds the edit key. It opens `/quiz?edit={id}`, which loads saved answers from `GET /v1/profiles/{id}` (sent with the key) and lands on the Check step's summary.
- From that summary, the user can jump straight to any step (Values, Politics, Your stuff), change only what they want, and save. There's no forced walk through every step.
- Changing **length**: questions the new list adds must be answered before saving; answers to questions it drops are kept on the profile but ignored, so switching back restores them.
- Changing **mode**: adding Politics or Values requires completing that step; removing one keeps its answers but ignores them.
- Save is `PATCH /v1/profiles/{id}` with the key. The share link and id stay the same, so links already shared show the updated report. The report shows "Updated \<date>".
- The fit balance on the report is also saved through `PATCH` when the key is present; viewers without the key can move the balance, but it is not saved.

### Backend for saving and editing

| Change | Endpoint | Detail |
| --- | --- | --- |
| Changed | `POST /v1/profiles` | Also returns `edit_token` (once) |
| New | `GET /v1/profiles/{id}` | Returns stored answers, items, mode and length; requires header `X-Edit-Token` |
| Changed | `PATCH /v1/profiles/{id}` | Requires `X-Edit-Token`; accepts any subset of the POST body plus `fit_politics_weight`; recomputes the report |
| Changed | `DELETE /v1/profiles/{id}` | Requires `X-Edit-Token` |

Migration: `profiles` gains `edit_token_hash bytea NOT NULL`, `updated_at timestamptz`. Compare tokens in constant time. Rate-limit failed token checks per IP (10 per minute). Existing profiles without a key stay viewable; they can't be edited.

## Backend changes

All changes are additive: new migrations from the next free number, new optional response fields, new endpoints. Keep v1/v2 contract tests passing; update `api/openapi.yaml` in the same PR as each change.

### Seed files

- `seed/quiz_values.yaml`: `questions: [{id, text, category, issue_code, lists: [short|medium|long]}]`, in display order.
- `seed/quiz_politics.yaml`: `statements: [{id, text, topic, axis: economy|choices, agree_direction: +1|-1, lean: a|b, lists: [...], votes: [{congress, chamber, roll, yea_means: agree|disagree}]}]`.
- A loader test fails if a values question's `issue_code` is not `coverage: good`, if a statement has no `votes`, or if any list breaks the balance rules in Political questions (per axis, + and − agree directions within 1; `lean` split evenly).

### Roll-call ingest (new source `rollcall`)

- Source: member votes for each roll call named in `seed/quiz_politics.yaml`, from Voteview or congress.gov (public domain). Confirm endpoint and terms in `docs/source-notes.md` before building, as with every source.
- Tables: `roll_calls (congress, chamber, roll, date, question, PRIMARY KEY (congress, chamber, roll))` and `member_votes (congress, chamber, roll, bioguide_id, vote CHECK (vote IN ('yea','nay','present','not_voting')))`.
- Join to FEC recipients by `bioguide_id` ↔ FEC candidate id (crosswalk from the congress-legislators dataset, also public domain).
- Nightly job computes `company_political_positions (entity_id, axis, position real, dollars_mapped numeric, cycle_from, cycle_to, computed_at)` for ultimate parents with FEC money, per the Math rules in the alignment map section.

### Statement mapping (LLM batch job)

Each political statement needs an agree direction and 1–3 matching congressional roll-call votes. A batch job proposes these with an LLM; no one has to fill them in by hand.

1. **Candidates:** for each statement, pull roll calls from the current and two previous Congresses whose bill title, question or subject matches the statement's topic keywords (from the ingested `roll_calls` plus bill summaries from congress.gov). Keep the 30 best keyword matches.
2. **Proposal:** the hosted frontier model (the batch LLM budget from spec v2 A.2) gets the statement, its axis and the candidates, and returns JSON: `agree_direction`, up to 3 roll calls each with `yea_means: agree|disagree`, and a one-sentence reason per choice quoting the bill title.
3. **Self-check:** run it twice with differently worded prompts. Accept a statement only if both runs agree on the direction and share at least one roll call with the same `yea_means`. Keep only the shared roll calls.
4. **Sanity checks (code, no LLM):** every roll call exists in `roll_calls`; the vote was not near-unanimous (the losing side has ≥ 10% of members), because a vote everyone took the same way says nothing about position; the direction matches the axis definition in the seed.
5. **Failures:** a statement that fails steps 3–4 is dropped from the lists, and its slot goes to a replacement statement from a reserve list in the seed that keeps the balance rules. The run fails loudly if a list can't be filled.
6. **Output:** results are written to `seed/quiz_politics.generated.yaml` with model, `prompt_version` and the reasons, and cached in `llm_calls` so reruns cost nothing. `ce politics review` prints a one-screen table of statement, direction, roll calls and reasons for a quick look; reading it is optional, not required for launch.

### Placement threshold (data-driven)

There is no fixed dollar minimum. A company gets a political position only when the data pins it down:

- It funded at least 3 different lawmakers with mapped votes, and
- the position is stable: resample the company's recipients with replacement 200 times (weighted by dollars), recompute the position each time, and require the standard deviation to be ≤ `POLITICS_MAX_SD` points on each axis (default 15).

After the first full roll-call run, the job logs how many companies pass at 10, 15 and 20 points and how many fail only because of too few recipients; that report was reviewed on 2026-12-10 and the 15-point default was kept: it sits at the knee of the curve, where the median bootstrap SD is well inside the threshold, while relaxing to 20 adds only a modest number of noticeably noisier placements. It can still be changed in config (`POLITICS_MAX_SD`). Store `position_sd` per axis in `company_political_positions`.

### API

| Change | Endpoint | Detail |
| --- | --- | --- |
| New | `GET /v1/quiz` | Returns both question sets with lists and per-length counts; Politics included only when `rollcall` is `ok` |
| Changed | `POST /v1/profiles` | Accepts `mode`, `length`, `values_answers {id: 0..4}`, `politics_answers {id: -2..2, or "skip"}`; server derives `issue_weights`; `dealbreakers` ignored for new profiles |
| Changed | `GET /v1/profiles/{id}/report` | New payload defined in Report generation (`by_balance`, `swaps`, `you`, `issue_bars`); no dealbreakers, profile type, alignment band or coverage meter for new profiles |
| New | `GET /v1/profiles/{id}/map` | \`{you: {economy, choices}, products: \[{id, label, owner, alternatives}\], companies: \[{entity\_id, name, kind: owner |
| Changed | `GET /v1/entities/{id}/scores` | Unchanged shape; the frontend filters `coverage: none` |

Also new: `GET /v1/featured_chains` (up to 10 qualifying brands with lineage and parent incident count, rebuilt nightly; see Home). The seed file `seed/quiz_politics.yaml` also holds a `reserve` list of extra statements, each with axis, direction and lean, used to fill slots the statement-mapping job drops.

### Migration

`profiles` gains `mode text`, `length text`, `values_answers jsonb`, `politics_answers jsonb`, `political_position jsonb`, fit\_politics\_weight real NOT NULL DEFAULT 0.5 (plus the edit-key columns in Saving and editing reports). Existing profiles keep working; their report shows no map link.

## Build order, acceptance and open questions

### Build order

1. Theme tokens, header, footer, logo and shared components; restyle existing pages.
2. Seed files and `GET /v1/quiz`; Start, Values, Your stuff, Check and Done steps in Values mode.
3. `POST /v1/profiles` changes and report changes (no dealbreakers, omit `coverage: none`), plus edit keys, saved reports on this device and Edit answers.
4. Home page and company page changes.
5. Roll-call ingest, crosswalk and `company_political_positions`.
6. Politics step, `GET /v1/profiles/{id}/map`, alignment map page; turn on Politics mode.

Steps 1–4 ship without step 5. Politics mode stays hidden until step 6 passes acceptance.

### Acceptance

- [ ] Each mode × length combination shows exactly the question counts in the Quiz flow table.
- [ ] No quiz page shows a data badge, a dealbreaker control, or a length switch.
- [ ] No report or company page shows an issue with `coverage: none`, or the words "not enough data".
- [ ] Continue stays disabled until every question on the step has an answer (Skip counts); reload mid-quiz keeps answers.
- [ ] Map plot is square at 1280px and 390px widths; list section height equals chart section height at 1280px.
- [ ] Map user position and company distances match a hand-computed fixture (3 statements, 2 companies) to the point.
- [ ] Selecting products in the dropdown changes both chart marks and list rows; hover on a row and on a mark show the same tooltip and lines.
- [ ] Every political list meets the balance rules (loader test); every shown statement passed the LLM self-check and sanity checks; companies are placed only when they pass the placement threshold.
- [ ] The home chain card animates, rotates every 6 s, pauses on hover, focus and hidden tab, and shows a static first chain with previous/next under reduced motion.
- [ ] Lighthouse accessibility ≥ 95 on `/`, `/quiz`, `/r/{id}`, `/r/{id}/map`; full quiz is keyboard-only completable.
- [ ] Playwright: Values-only quiz → report; Both quiz → report → map; product filter on the map; edit answers from the report, change length and one answer, save, and the same share link shows the update; the new report appears under Your reports; the share link alone cannot open Edit answers, PATCH or DELETE (403).

### Open questions

- [x] After the first roll-call run, check the placement-threshold report and keep or adjust `POLITICS_MAX_SD` (reviewed 2026-12-10; kept at 15).
- [ ] Skim `ce politics review` once after the first statement-mapping run (optional).
