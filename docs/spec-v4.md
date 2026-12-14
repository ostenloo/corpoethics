# Spec: one alignment map, plus a WebAssembly renderer experiment

**For:** a coding agent working in the corpoethics SvelteKit 2 / Svelte 5 app (`web/`).
**Replaces:** `/map` (public map) and `/r/[id]/map` (report map) as they stand after the mockups3 redesign.
**Read first:** `web/src/routes/map/+page.svelte`, `web/src/routes/r/[id]/map/+page.svelte`, both `+page.server.ts`, `src/lib/theme.css`, and the Playwright specs for both routes.

---

## 0. Summary

1. **Merge the two maps into one public `/map`.** A report becomes a layer on top of it: `/map?report=<profileId>` adds a "you" mark and marks the reader's own companies that can be placed. Companies that can't be placed do not appear on the plot.
2. **Keep and extend zoom, fit and pan** on the merged map: buttons, drag, wheel, pinch-to-zoom about the cursor, and the keyboard.
3. **Build three renderers of the same plot** so the feel can be compared: `/map` draws one inline `<svg>`, `/map/canvas` draws the same marks on a `<canvas>` in TypeScript, and `/map/wasm` draws them on a `<canvas>` from Rust → WebAssembly. Everything outside the plot box — loader, banner, frame, sidebar, gestures, copy — is shared, so the only variable is the drawing. Build all three up front: canvas-in-TS is the control that separates “canvas beats DOM” from “WASM beats JS”.

---

## 1. Decisions already made

| # | Decision |
|---|---|
| D1 | There is one map at `/map`. `/r/[id]/map` becomes a **301 redirect** to `/map?report=[id]`. Delete its `+page.svelte`. |
| D2 | `?report=<id>` and `?company=<slug>` can be combined. |
| D3 | The reader's companies with no position are **not drawn**. ~~A line above the plot says how many can't be placed and why~~ — **superseded**: the count line was removed at Austin's request, and the banner itself followed it (see §7). |
| D4 | The "you" mark gets its own icon (the existing target icon). The reader's placed companies get their own. ~~An orange diamond~~ — **superseded by D10**: an orange target. |
| D5 | Fitting the view includes the reader's dot, so "you" is never pinned to an edge at fit. |
| D6 | "Closest to you" is measured on the **true −100…100 scale**, never in plot pixels, so zooming never changes who is closest. |
| D7 | A map that includes a report is never cached publicly, because sharing a `?report=` URL shares the reader's political position. ~~and there is a visible "View without your report" link~~ — **superseded**: the link was removed at Austin's request. ~~`no-store` still stands~~ — **superseded (12 Dec 2026)**: it is now `private, max-age=300, stale-while-revalidate=3600`. `private` is what keeps a shared `?report=` URL out of every shared cache; `no-store` only added hiding it from the back button on a shared machine, and cost a full recompute of the report on every reload. The public map is `public` with the same ages. |
| D8 | **Both axes are reoriented** so that positive means *more* government. This inverts the sign of every stored and computed position, and needs a backend change plus a data migration — see §3A. |
| D9 | `/map` renders the plot as **one inline `<svg>`**, not absolutely-positioned DOM nodes. Three renderers are compared: `/map` (SVG), `/map/canvas` (canvas in TypeScript) and `/map/wasm` (canvas drawn from Rust). |
| D10 | The reader's placed companies use the **target icon in orange**, not a diamond. "You" is the same target in **olive** (`--olive`). |
| D11 | Marking a company **persists in `localStorage`, keyed by report id**, and stores only the companies the reader explicitly marked. **Revised:** marking is driven from the plot as well as the sidebar — clicking a dot toggles it — and a marked dot is drawn as in mockups4: a solid `--orange` fill plus a `--orange` ring at `r + 5`, not a hollow `--ink-2` ring. |

### Defaults the agent should use unless Austin overrides them
- **Swaps (`kind: "alternative"`) are dropped from the map entirely.** The backend currently suggests junk (alphabetically-first companies), and showing them would undermine everything else. Bringing them back later is a separate task.
- **The product filter (`Products: …`, `menuitemcheckbox`) is dropped.** It is replaced by an "Only companies behind my products" checkbox in the sidebar.
- **The dashed owner→swap link lines are dropped** along with swaps.

---

## 2. Files

```
web/src/lib/server/alignmentMap.ts      NEW  shared loader for /map and /map/wasm
web/src/lib/map/model.ts                NEW  types + view math + formatting (pure TS)
web/src/lib/map/gestures.ts             NEW  pointer / wheel / pinch / keyboard input
web/src/lib/map/PlotFrame.svelte        NEW  legend, zoom buttons, scale note, ticks, axis captions
web/src/lib/map/CompanySidebar.svelte   NEW  searchable list (moved out of the page)
web/src/lib/map/ReportBanner.svelte     NEW  the reader's layer summary / error notes
web/src/routes/map/+page.server.ts      REWRITE  calls the shared loader
web/src/routes/map/+page.svelte         REWRITE  SVG renderer
web/src/routes/map/canvas/+page.server.ts NEW  calls the shared loader
web/src/routes/map/canvas/+page.svelte  NEW  canvas-in-TypeScript renderer (the control)
web/src/routes/map/wasm/+page.server.ts NEW  calls the shared loader
web/src/routes/map/wasm/+page.svelte    NEW  canvas renderer host (Rust)
web/src/routes/r/[id]/map/+page.server.ts  REWRITE  301 redirect
web/src/routes/r/[id]/map/+page.svelte  DELETE
web/wasm/alignment-map/                 NEW  Rust crate (Cargo.toml, src/lib.rs, src/view.rs)
web/src/lib/wasm/alignment-map/         GENERATED by wasm-pack (decide: commit it or build in CI, see §8.5)
```

The page-level pieces (`PlotFrame`, `CompanySidebar`, `ReportBanner`, `gestures`, `model`) are shared, so the **only** difference between the three routes is what renders inside the plot box.

---

## 3. Data loading — `$lib/server/alignmentMap.ts`

`loadAlignmentMap(url, fetch, setHeaders): Promise<AlignmentMapData>`

```ts
interface AlignmentMapData {
  companies: MapCompany[];       // the public field, sorted by dollars_mapped desc
  count: number;
  highlight: string | null;      // ?company slug
  report: ReportLayer | null;
  reportStatus: 'none' | 'ok' | 'missing' | 'failed';
}
interface ReportLayer {
  profileId: string;
  you: { economy: number; choices: number } | null;  // null = not placeable yet
  youAnswered: number;                                 // answered_economy + answered_choices
  placed:   { entity_id: string; products: string[] }[];
  unplaced: { entity_id: string; slug: string; name: string; products: string[] }[];
}
```

Rules:
- Load `GET /v1/politics/map` and, only when `?report` is present and valid, `GET /v1/profiles/{id}/map`, **in parallel** (`Promise.all`).
- Validate `report` as a UUID before calling the API. If it's invalid, set `reportStatus: 'missing'`.
- A failure of the public map is a `502`, as now. A failure of the report **never fails the page**: a 404 or 400 gives `'missing'`, any other error gives `'failed'`, and the public map still renders.
- When `?report` is present at all, ~~call `setHeaders({ 'cache-control': 'private, no-store' })`~~ — **updated (see D7 & [`spec-v5.md`](spec-v5.md))**: call `setHeaders({ 'cache-control': 'private, max-age=300, stale-while-revalidate=3600' })` for `?report=` (and `public, max-age=300, stale-while-revalidate=3600` without `?report=`), keeping `<meta name="robots" content="noindex">` for report maps. Check that nothing else (for example `hooks.server.ts`) already sets `cache-control` on this route, since SvelteKit throws if a header is set twice.
- Build the layer **from owners only**:
  - Group `products[]` by `owner` to get the product labels for each owner (deduplicated).
  - An owner is **placed** if it exists in the public field. If the profile marks it `placed` with coordinates but it's missing from the public field (the two endpoints were computed at different times), append it to `companies` so it still renders.
  - Otherwise it's **unplaced**. Sort unplaced owners by name.
- `you` is set only when `has_political_position` is true **and** both `you.economy` and `you.choices` are non-null. Don't fall back to `?? 0` like the old page did: that drew people at a made-up origin.
- **Resolve `?company=` to the company that holds the position (added).** A brand is
  never in the field: the PAC belongs to the company that owns it, and
  `/v1/entities/{id}/political` already rolls giving up to the ultimate parent — which
  is why `/e/doritos` shows PepsiCo's $207K. When the slug is not in the field, fetch
  `/v1/entities/{slug}`, and if its `ultimate_parent_id` **is** in the field, highlight
  that company and return `highlightVia: { name, slug }` so the page can say whose dot
  it is. One extra request, only on a miss. If the parent is unplaced too, it is a
  genuine miss and `highlightVia` stays null.
  Without this, a reader clicking "see where it sits on the alignment map" from a brand
  page was told the company has no federal PAC giving on record, directly contradicting
  the PAC block they had just read.

Both `+page.server.ts` files become one line: `export const load = ({ url, fetch, setHeaders }) => loadAlignmentMap(url, fetch, setHeaders);`

---

## 3A. Axis reorientation (D8)

Today: `+economy` = more market-led, `+choices` = fewer government rules.
**After:** `+economy` = *more* government in the economy, `+choices` = *more* government
in personal choices. Both axes flip sign.

### Where the sign actually lives
Both the reader's position and every company's position multiply by the same value,
`agree_direction` on each political statement:

- `internal/sources/rollcall/positions.go:60` — `sums[st.Axis] += val * st.AgreeDirection` (the reader)
- `internal/sources/rollcall/positions.go:177` — `score := voteDir * st.AgreeDirection * 100` (companies)

So there is **one source of truth**: `seed/quiz_politics.yaml`. Do not negate at the
call sites.

### The change
1. **Flip `agree_direction` on all 24 statements** in `seed/quiz_politics.yaml`, and
   update the convention comment at lines 4–5 to the new meaning.
   Spot-check: "Corporate tax rates should stay low…" becomes `-1`; "The federal
   minimum wage should be raised." becomes `+1`.
2. The balance check at `internal/seed/quiz.go:175` counts positive vs negative
   directions per axis. Flipping every statement swaps those two counts, so a balanced
   list stays balanced — but re-run `ce seed` and confirm it still validates.
   `lean: a|b` is independent of `agree_direction` and must **not** be touched.
3. `cmd/ce/politics.go:37` only prints the direction. No change.

### The data migration
- **Company positions** are stored in `company_political_positions`. Recompute rather
  than negate: `ce seed && ce politics positions`. Confirm `max(position_sd)` is
  unchanged (SD is unsigned) and that the row count matches the previous run.
- **Reader positions** are stored in `profiles.political_position` (jsonb), and
  `internal/api/report.go:214` **prefers the stored value over recomputing**. Left
  alone, every existing reader would keep their old position on a map whose companies
  have moved — they would appear on the wrong side.
  Measured on live data: 14 profiles, 6 with a stored position, and **0 with a stored
  position but no `politics_answers`**. So the migration is safe:

  ```sql
  UPDATE profiles SET political_position = NULL WHERE political_position IS NOT NULL;
  ```

  Every affected profile re-derives from its answers against the new seed on next read.
- **Deploy seed and recompute together.** Between the two, readers and companies would
  disagree about which way is which.

### Follow-up worth noting, not in scope
`report.go:214` preferring a stored position over deriving it is a latent bug beyond
this change: the column silently drifts from the seed whenever the seed changes. Prefer
deriving always, and keep the column only as a cache.

### Copy to update with the signs
- `seed/quiz_politics.yaml` lines 4–5 (the convention comment).
- Axis captions on both maps (§6A.6 below is superseded by the new wording).
- `docs/spec-v3.md` lines 121–122 and 183 describe the old orientation. Mark them
  superseded by this spec rather than editing history.

**New captions** (from mockups4):

```
↑ More government in personal choices      e.g. abortion limits, drug bans, gun background checks
↓ Less government in personal choices      e.g. legal abortion and marijuana, fewer gun restrictions
← Less government in the economy           e.g. lower corporate taxes, less regulation, wages set by the market
→ More government in the economy           e.g. higher corporate taxes, more regulation, a higher minimum wage
```

---

## 4. View model — `$lib/map/model.ts`

Pure functions only, so they can be unit-tested. The Rust crate mirrors these function by function (§8.3).

```ts
type Bounds = { x0; x1; y0; y1 };          // data units
type View   = { zoom; panX; panY };         // zoom = multiple of the fitted window; pan = centre offset, data units
MIN_ZOOM = 0.2;  FIT_VIEW = { zoom: 1, panX: 0, panY: 0 }
ZOOM_PCTS = [25, 50, 75, 100, 150, 200, 300, 500]   // superseded ZOOM_STEP = 0.7; see §6A.11
```

- **`fitBounds(points, you?)`**: a **robust fit** (superseding min/max; see §6A.1). On each axis, take the 2nd–98th percentile of companies, widen it to include `you` and the `?company` highlight, pad by 8% of the range, then **clamp to −100…100**. With no points, use −100…100.
- **`maxZoomFor(f)`** = `max((100 + |cx|)/hx, (100 + |cy|)/hy, 1)`. **This fixes an existing bug:** the current code uses `100 − |cx|`, which stops before the window covers the far side of −100…100.
- **`clampView(f, v, maxZoom)`**:
  - Clamp `zoom` to [MIN_ZOOM, maxZoom].
  - **Snap to 1 if within 0.02**, so pinch and ctrl-wheel can land on "fit".
  - Pan slack is `mx = hx_fit · (1 − zoom)` (no slack when zoom ≥ 1); clamp the *stored* pan to ±slack. The current code clamps only when drawing, which leaves a dead zone after dragging past the edge.
- **`viewBounds(f, v)`**: the centre is the fit centre plus pan, and the half-sizes are the fit half-sizes times zoom.
- **`zoomAt(f, v, factor, fx, fy, maxZoom)`**: zooms while keeping the data point under (fx, fy) fixed, where fx and fy are 0…1 from the top-left. Formula: find the point `p` under the cursor; the new half-sizes are `h' = h_fit · zoom'`; the new centre is `cx' = px − (fx − ½)·2hx'` and `cy' = py + (fy − ½)·2hy'`; then clamp.
- **`panPixels(f, v, dx, dy, w, h, maxZoom)`**: positive dx and dy move the field right and down, following the pointer. `panX −= dx·(x-range/w)`, `panY += dy·(y-range/h)`, then clamp.
- ~~**`centreOn(f, v, x, y, maxZoom)`**: used by the sidebar's locate button~~ — **superseded by `reveal` (§6A.11).** `centreOn` stays, as the pan half of `reveal`, but it is not what the locate button calls: on its own it was a no-op at fit.
- **`reveal(f, v, x, y, maxZoom)`**: what the locate button calls. Returns `v` unchanged if the point is already in the window; pans (`centreOn`) if the point is inside the *fitted* box; otherwise widens the window by the least that contains it. See §6A.11.
- **`zoomRungs(maxZoom)` / `nextZoom(current, dir, maxZoom)`**: the zoom button ladder (§6A.11). `dir` is `+1` to magnify, which is a *smaller* zoom multiple.
- **`ticks(b)`**: **round-number ticks** (superseding the quarter-point ticks; see §6A.4). Choose a step from {1, 2, 5, 10, 20, 25, 50} that gives 4–6 ticks across the window, and place ticks at multiples of that step, so 0 is a tick whenever it's in view. Gridlines go at the same values. Each tick returns `{ v, pos, label, zero: v === 0 }`.
- **`distance(a, b)`** = `hypot` on the true scale.
- **`nearCentre(c)`** = `|economy| < 15 && |choices| < 15` (used for the caveat in §7).
- **`dotDiameter(dollars, max)`** = `5 + sqrt(dollars/max)·11`, unchanged.
- ~~**`noteFor(bounds, view)`** returns the honesty note~~ — **superseded**: the note was removed at Austin's request and `noteFor` with it (see §6A.5). The axis tick labels already carry the window the fit settled on, on the true scale.
- Also move `monogram`, `signed`, `money` and `shortName` here.

**True zero:** draw zero as its own darker line at the exact position of 0 whenever 0 is in view. Today the zero line is just "the tick that happens to be nearest zero", which is wrong after panning.

---

## 5. Input — `$lib/map/gestures.ts`

`attachGestures(el, target): () => void`, where the target has `canPan()`, `panBy(dx, dy)`, `zoomAt(factor, fx, fy)` and `onDragChange?(bool)`. Both renderers use it, so input behaves identically on both.

| Input | Behaviour |
|---|---|
| `−` / `+` / fit buttons | **Snap to the next rung** of `ZOOM_PCTS` about the **centre** (superseding ×0.7 / ÷0.7; see §6A.11), or reset to `FIT_VIEW`. Each button is disabled at its limit. |
| Mouse drag / one-finger drag | Pans, **only when zoomed in** (`zoom < 0.999`). |
| Wheel / two-finger trackpad scroll | Pans, **only when zoomed in**. At fit the page scrolls normally, as now. |
| Ctrl/⌘ + wheel, and trackpad pinch (which browsers report as ctrl+wheel) | Zooms about the cursor at any zoom level: `factor = exp(deltaY · 0.0025)`. |
| Two-finger touch pinch | Zooms about the midpoint (`factor = prevDist / newDist`) and pans with the midpoint. |
| Keyboard, plot focused | Arrows pan 40px (Shift: 120px) when zoomed in; `+`/`=` zoom in; `-` zooms out; `0` fits. |

Implementation notes:
- Track moves on `window`, not with pointer capture (keep the existing comment explaining why).
- **Attach the wheel listener with `addEventListener('wheel', …, { passive: false })`.** Do not use Svelte's `onwheel` attribute: if Svelte registers it as passive, `preventDefault()` is silently ignored and the page scrolls under the map. Check whether the current `/map` has this bug.
- Normalise `deltaMode` (lines ×16, pages ×the element's height).
- A lone touch at fit is still tracked, because a second finger may arrive and make it a pinch. A lone mouse press at fit does nothing.
- CSS: the plot gets `touch-action: pan-y` when it cannot pan and `touch-action: none` when `.pannable`. On mobile the fitted plot can pan across the full score scale at 100%. Fit to data recentres it. See [the mobile spec](spec-v5.md).
- The plot box becomes focusable (`tabindex="0"`) with `role="application"`, `aria-roledescription="map"`, and an `aria-label` that states the key bindings and that the sidebar lists every company. Add a visible `:focus-visible` outline.
- Add a small readout next to the zoom buttons: `{round(100/zoom)}% · pinch or Ctrl/⌘ + scroll to zoom[, drag to pan]`.

---

## 6. The SVG page — `/map`

The plot is **one inline `<svg>`** with a `viewBox` in plot units (the mockup uses
`0 0 900 600`), not 455 absolutely-positioned nodes. This keeps per-dot
`data-testid`s, CSS hover and dev-tools inspectability while avoiding the style
rewrites per frame that §8.1 is really about — so it is both the nicest option and a
fairer baseline for the comparison.

### Marks, back to front
1. The "half of all companies" contour (§6A.3; replaces the density cells).
2. Gridlines at the round-number ticks, then the darker zero lines.
3. ±1 SD ellipses (behind "Uncertainty", as now) and the dashed ellipse for the highlighted company.
4. **Field dots:** sized by dollars, `--ink-2` at 0.75. Dots outside the window are pinned to the edge as hollow `--control` rings. The hovered dot turns `--orange-2`.
5. **The reader's companies:** the same target icon as "you" but in `--orange` (a 10px ring at 2.5px with a 5.5px filled core), drawn above field dots. Outside the window it is drawn hollow (`--orange-soft`).
6. Name labels:
   - **With a report:** label the reader's placed companies that are in view, up to 12, with an orange border.
   - **Without one:** label the top 7 givers in view, as now.
   - Never label the highlighted company here (it has its own tag).
   - Below 640px, hide all labels except the reader's.
7. `?company` highlight: keep `.pin-ring`, `.pin-core` and `.pin-mono` exactly as they are. When `highlightVia` is set, the note above the plot reads "**Morningside Coffee** is owned by **Halvard Group**, which is the company that gives the money — it's the ringed dot", so a brand slug never silently becomes someone else's dot. **The tag flips to the left when the company is near the right edge** (new).
8. **You:** the same 24-viewBox target in `--olive` (`#5e6b22`) at 26px, plus a "You" pill in `--olive` with `--card` text. Always on top. At 0.7 opacity when pinned to an edge. Olive keeps "you" distinct from both the ink field and the orange of your own companies.
9. (Quadrant counts move out of the plot into the axis captions; see §6A.6.)
10. Hover tooltip, `data-testid="map-tooltip"`: name, "Makes your X" if it's one of the reader's companies, both scores, the PAC giving line ("$3.9M to 262 lawmakers"), and "N points from you" if there is a report. Flips left or up near the far edges.

Keep the dots `aria-hidden`, and keep hover delegated from one listener on the plot. While a drag is in progress, don't update hover.

### Page copy
- **Intro (revised):** the H1, the lead paragraph explaining how dots are placed, and the "Take the quiz to add your dot" CTA are removed. The page opens with just the "Alignment map · N companies" eyebrow and the map.
- The `map-highlight-missing` copy must not claim the company has no PAC giving — after the brand resolution above, a miss means the company is not placed, which is a different thing: "That company isn't on this map. Only companies with a federal corporate PAC of their own are placed here, and a brand appears under whichever company owns it."
- Add `<meta name="robots" content="noindex">` when there is a report.
- Keep the footnote word for word.

---

## 6A. Visual fixes from the live page (screenshot, 11 Dec 2026)

These apply to both renderers. Where they conflict with §4 or §6, this section wins.

### 6A.1 The view at "fit" is barely fitted
The live note reads "Economy runs −101 to 105", which is *wider* than −100…100 while the same note claims the axes are fitted. The min/max fit is driven by a handful of outliers (−86.7, +90.8), so the 455 companies still collapse into a blob that fills about 15% of the plot.
- Use the robust fit from §4 (2nd–98th percentile, clamped to ±100). On live data this should give roughly −20…+75 on economy and −15…+25 on choices, so the core cluster fills the plot.
- Companies outside the fitted window are pinned to the edge as hollow dots (as now). Add a small edge badge on each side that has any, e.g. "6 more →", positioned at the median pinned position on that edge. Clicking it zooms out just far enough to include them.
- The fit can no longer go past ±100, so remove that case from the note text.

### 6A.2 Labels collide in the centre
"General Dynamics", "Comcast", "BOEING CO", "AT&T", "UBS" and "The Home Depot" are stacked on top of each other and none can be read. **Revised:** only the reader's **selected** companies are labelled — the ones they marked (target button) plus the company they arrived with (`?company`). Nothing is auto-labelled: the top-N givers and the reader's own companies are no longer labelled on their own. Placement is **greedy**:
- **Candidates:** the marked companies and the `?company` highlight (the ringed pin). No other companies are labelled.
- For each label, try 8 candidate positions around its dot (right, left, above, below, then the diagonals). Estimate width as `chars × 6.4px + 12px`, height 18px.
- Accept the first position that overlaps no placed label, no higher-priority mark, and doesn't cross the plot edge.
- If none fits, try one **leader-line** placement: a label in the nearest free spot within 60px, joined to the dot by a 1px `--ink-2` line.
- If that fails too, **drop the label.** A dropped label is better than an unreadable pile.
- Re-run placement whenever the view changes, but only after 120ms with no interaction; hide labels while a drag or pinch is in progress.
- In the DOM renderer, labels stay DOM elements. In the WASM renderer, placement runs in Rust and the overlay only positions the results (expose `label_layout() -> Vec<f64>` returning `[index, x, y, anchorX, anchorY]…`).

### 6A.3 The density shading looks like a rendering glitch
The 12×12 grey squares look like broken tiles, not a distribution.
- Remove the cells.
- Draw field dots at **0.45 opacity** so overlapping dots darken naturally where
  companies pile up. (In SVG use `fill-opacity`; on canvas, `globalAlpha`. The earlier
  `mix-blend-mode: multiply` is not needed at this opacity and costs a compositing
  layer.)
- **Dropped:** the "half of all companies" contour, and the legend entry for it. The
  overlapping dots carry the density on their own.
- **Dropped:** the Uncertainty (±1 SD) toggle and the ellipses it drew. `economy_sd`
  and `choices_sd` stay in the payload and in the sidebar row text.

### 6A.4 Tick labels are odd numbers, and zero sits at "+2"
The live ticks read +46, +27, +7, −12, −32 and −101, −49, **+2**, +54, +105. The dark "zero" line is drawn at +2, so the page's claim that zero is marked is false.
- Use the round-number ticks from §4, with 0 always a tick when in view, and the darker zero gridline at exactly 0.
- Label zero as "0", with no sign.
- **Test change:** the drag test currently checks that the first `.x-ticks span` *text* changes. With round ticks, the text can stay the same after a short drag. Change it to check that the first tick's inline `left` style changes, or that `data-x0` changes (expose `data-x0`/`data-x1` on the plot box with the window's bounds).

### 6A.5 Controls row
- **Zoom group:** the buttons are crushed together and overlapping the "Zoom" label (the stray `.zoom-group,` selector bug). The group should be `display: inline-flex; gap: 4px`, with the label 8px from the group. ~~each button 38×38~~ — **superseded by mockups4**: each button is 30×30 with an 8px radius, a 1.5px `--line` border, a transparent background and `--muted` glyph; hover tightens the border to `--control`, and the pressed "fit" button takes `--fill` behind `--ink`. A thick ink border made these shout over the plot they sit above.
- **Legend:** the "sized by PAC dollars" and "Where most sit" swatches are invisible because they have no size. Swatches must be visible, as in §7.
- **Order** on one row: legend, then a flexible spacer, then Uncertainty and zoom on the right. Below 640px, wrap to two rows.
- **Honesty note:** ~~shrink it to a one-line caption under the plot title~~ — **superseded**: the note is **removed entirely**, titles and all, at Austin's request. It was shrunk first; three sentences of apparatus above the plot still earned less than the room they took. The honesty it was there for is carried by the axis ticks, which are labelled on the true −100…100 scale and show exactly the window in view, and by the zoom readout beside the buttons. **Also dropped earlier:** the mustard "Fitted" pill and the "What does this mean?" disclosure.

### 6A.6 Quadrant counts are unlabelled numbers
48 / 235 / 53 / 119 in the corners have no explanation and sit on top of dots.
- **Remove the corner pills from the plot.** Nothing replaces them: the per-axis counts
  proposed earlier are also dropped, and the axis captions carry only direction and
  examples (§3A) on desktop (`>= 900px`).
- **Mobile (`< 900px`, added in [`spec-v5.md`](spec-v5.md)):** the permanent axis captions and
  examples are omitted below 900 px. In their place, four transient axis chips sit inside the
  plot edges (hidden at rest, shown with a 150 ms fade while panning, pinching, wheeling,
  dragging, zooming or pressing arrow keys, and hidden 1.5 s after the last interaction),
  with a single key line (`↕ Personal choices   ↔ Economy`) below the x-ticks.

### 6A.7 Plot size and page width
At 2400px the whole card is about 1050px wide and the plot about 670px.
- **Keep this page's `.wrap` at the standard container width (`--container`, 1120px)** so it matches the homepage navbar and every other page. (Supersedes the earlier proposal to raise it to 1320px, which left the map card wider than the header/footer.)
- Change the plot's aspect ratio from 4/3 to **3/2** on screens ≥ 1100px. The fitted data is wider than it is tall, so this uses the space better.
- Give the sidebar a max width of 360px.

### 6A.8 Company names
"BOEING CO" appears in FEC capitals next to "The Home Depot".
- Add `displayName(name)` in `model.ts`:
  - If a name is all caps, title-case it, keeping an allow-list of acronyms (AT&T, UPS, UBS, IBM, 3M, CVS, HP, GE, PNC, BNY, …).
  - Strip trailing corporate suffixes (`CO`, `CORP`, `INC`, `LLC`, `COMPANY`, `CORPORATION`, with or without a comma or period).
- Use it everywhere a name is shown. Keep the raw name in `title` attributes and in search matching.
- Long-term, this belongs in the backend's canonical name; note that as a follow-up.

### 6A.9 Sidebar polish
- The grey bullet before each row means nothing. Replace it with the row's **rank number** (in display type, `--control`), or with the diamond/ring when the row is the reader's company or the highlight.
- **Dropped:** the "Show all 455 companies" button (revised). The list shows every company by default, scrolling inside the card; search results stay capped at 60.
- Make the list scroll inside the card at the plot's height on desktop, so the card has no empty strip at the bottom. The sidebar's max height = the plot column's height, kept in sync with a `ResizeObserver`.
- **Sort control:** a pill, as in mockups4 — `appearance: none`, no border, `--fill`
  background, 999px radius, `10px 34px 10px 14px` padding, with its own 12px chevron
  absolutely positioned 13px from the right and `pointer-events: none`. The bordered
  8px-radius box with the native arrow read as a form field in the middle of a card
  that has none.

### 6A.10 Hard shadow overlapping the ticks
The plot's 4px offset shadow sits on top of the first x-tick label. Increase the plot-grid `row-gap` under the plot to 12px, and give `.y-ticks` 6px more right padding.

### 6A.11 At fit, a selected company could be neither reached nor named

Three findings from using the shipped page, and what replaced them.

**The locate button was a no-op at fit.** The pan slack is `hxFit · (1 − zoom)` and the
half-window is `hxFit · zoom`, so their sum is `hxFit` at every zoom: panning only ever
reaches inside the *fitted* box, and at `zoom >= 1` there is no slack at all. The fit is
the 2nd–98th percentile, so the ~20–30 companies it pins to the edge sit outside that box
at every zoom level — exactly the extremes a reader goes looking for, and exactly what
`centreOn` could never bring into view. `reveal` (§4) replaces it: already in view → no
change; inside the fitted box → pan; outside it → widen by the least that contains the
point, plus the same 8% padding `fitBounds` uses. Verified against the live 453: marking
Wynn Resorts (economy −87) now moves the window from x0 −32.1 to −95.9 at a 49% zoom,
where before nothing moved at all.

**An edge-pinned dot lost its name.** Label placement excluded `outside` marks, so a
company the reader had selected was left as an anonymous hollow ring at the frame. Labels
now include edge-pinned selections, prefixed or suffixed with a caret on the dot's side
(`‹ Wynn Resorts`) so the name reads as a direction rather than a position. The existing
candidate order already flips inward at the edges, so no new placement logic was needed.

**The zoom readout walked odd numbers.** A geometric ×0.7 step read 143%, 204%, 291%,
416% and then a partial clamped step at each end, and a pinch left it anywhere at all.
The buttons now snap to the next rung of `ZOOM_PCTS` instead of multiplying: on live data
the ladder is 100 → 150 → 200 → 300 → 500% in, and 100 → 75 → 50 → 25% out, with the
widest rung appended only when the data-dependent limit falls short of the last round
one. From a pinched 237%, `−` gives 200% and `+` gives 300%.

### 6A.12 The plot had no route to a company page
Dots were selectable but not navigable: the only link to `/e/{slug}` was in the sidebar
row, and the hover card was `pointer-events: none`.
- **The hover card is the link.** It becomes an `<a href="/e/{slug}">` carrying a
  `data-id` of its own, so the plot's delegated hover keeps it alive under the cursor,
  with an "Open company page →" line. Clearing the hover is now delayed 140ms while
  setting it stays immediate: the card is anchored at `translateY(-115%)`, which leaves a
  ~15px sliver of bare plot between it and its dot, and an immediate clear destroyed the
  card the reader was moving toward. `onPlotClick` ignores clicks inside `.tip`, and the
  card stops `pointerdown`, so a press on it never starts a pan and never toggles a mark.
- **Picking a dot points the sidebar at it.** Clicking a dot sets a `focusId`; the sidebar
  scrolls that row into view (`block: 'nearest'`, with `scroll-margin-top` to clear the
  sticky head) and flashes it. This is the only route from a dot to a company page on
  touch, where there is no hover card, and it carries the keyboard route too.
- **Not done: clickable labels.** 11px SVG text is a thin target, it fights the drag
  gesture (a real `<a>` navigates even after a 40px pan), and labels are hidden below
  640px.
- **Only the card's "open" row takes the pointer.** Making the whole card the link gave
  it `pointer-events: auto`, which turned a 165×102 card into a shield that followed the
  cursor: measured on the live field it covered 41 dots at once, and a click aimed at one
  of them opened the *card's* company rather than selecting the dot. The card body is
  `pointer-events: none`; only `.tip-go` opts back in, and it hugs whichever edge faces
  the dot (`.tip.below` moves it to the top via `order`) so reaching it never crosses the
  inert body. The shadow drops from the whole card to a 144×26 row — 21 dots over the
  densest part of the cluster — and what it shadows is a visible link rather than blank
  card. The sidebar route (click a dot, its row scrolls into view) remains the other way
  to the company page.
- **The card flips on both axes.** §6.10 said "flips left or up near the far edges", but
  only the left flip was built, on a fixed `x > 0.6·VW` threshold — so a dot in the top of
  the plot had its card cut off by the frame (`.plot-box` is `overflow: hidden`, for the
  rounded border). Both the plot box and the card are now measured in CSS pixels with
  `bind:clientWidth`/`clientHeight`, and the card flips on whichever axis has no room:
  the SVG's 900×600 units say nothing about how big the card actually is. The measured
  sizes are seeded with a typical card (170×96) rather than 0, so the first hover is
  already placed correctly instead of flipping a frame later. Verified inside the frame
  at all eight edges and corners, down to a 390px viewport where the plot is 207px tall
  and the card is 100px.
- **"Your companies first" is a pinned group, not a sort option.** A sort mode would make
  the rank column lie, since rank was the row's position in the rendered list. The
  reader's companies, the `?company` pin and anything marked go into a sticky **Yours**
  group above a sticky **All companies** group, and rank is now computed from the
  company's place in the chosen sort — so a pinned row reads "455", not "1".
- **Both groups collapse.** Each head is a button with `aria-expanded` and a chevron that
  turns — down when open, right when shut — plus the group's count, which is what makes a
  shut group legible rather than a head above nothing. Collapse is per view and not
  persisted. The single ungrouped list (nothing selected) has no head and so cannot be
  collapsed; collapsing it would leave nothing. Picking a dot reopens whichever group
  holds its row, because marking moves a company into **Yours** and a shut **Yours**
  would hide the only sidebar feedback the click produces.

### 6A.13 The party bar had no key
The PAC-giving bar on `/e/{id}` is three colours — `--control` for Republicans,
`--mustard-soft` for Democrats, `--fill` for everyone else — and nothing said which was
which. The legend below it states all three shares in words, so the information was on
the page, but the colours were unreadable on their own.

Each segment now names itself on hover, and on tap, in a card matching the alignment
map's: a swatch in the segment's own colour, the party, the share and the dollars. The
pointed-at segment takes an inset `--ink` rim so the card and the stripe it describes are
unmistakably the same one. The card anchors to the bar's start, middle or end depending
on which third the segment's centre falls in, rather than centring on the segment — a 1%
sliver is narrower than the card, and centring on it would hang the card off the edge.

The bar stays `aria-hidden="true"`. The legend already carries every share as text, so
this is a pointer convenience, not a second source of truth, and assistive tech should
not have to hear it twice.

---

## 7. Shared components

### `ReportBanner.svelte` (above the map card)
- **`ok` (revised twice):** there is **no banner**. The "You are at economy …" line, the
  "not enough political answers" line and the count line (`map-report-count`) went
  first; then the box and the second link went too. What remains is a single link,
  **"← Back to your report"** (`/r/{id}`, `data-testid="map-report"` — an existing test
  depends on both the label and the testid), rendered by the **page** as a plain link on
  the eyebrow row, right-aligned opposite "Alignment map · N companies". No border, no
  card, no pill: the reader gets one way back and nothing boxing it.
- **Dropped:** "View without your report". `cache-control: private, max-age=300, stale-while-revalidate=3600` (with `<meta name="robots" content="noindex">`) is what
  keeps a shared `?report=` URL out of shared caches (D7); the link was a second, weaker
  answer to the same problem and it cost a whole row of chrome. On mobile (`< 900px`, [`spec-v5.md`](spec-v5.md)), the page head keeps the single "← Back to your report" link when a report is present and shows "Take the quiz to add your dot →" when no report is loaded.
- `ReportBanner` is now only the two warning states, which still want a box of their own:
- **`missing`:** "That report link didn't match a report, so this is the public map without your dot." (`data-testid="map-report-missing"`)
- **`failed`:** "Your report couldn't be loaded right now…" (`data-testid="map-report-failed"`)

> **Resolved (was an open risk).** The count line was built, then removed at Austin's
> request, and on the next pass so were the banner box and the second link. D3's
> line-above-the-plot requirement and D7's visible-link requirement are both superseded.

### `CompanySidebar.svelte`
- Move the current sidebar here unchanged (`data-testid="map-company-list"`, search, the full company list in a scrollable area, links to `/e/{slug}`). It remains **the keyboard and screen-reader route to every company.**
- New sort, **"Closest to you"**: listed first and used as the **default** when `you` exists. Store the user's explicit choice separately from the default so the default can change without overwriting it.
- New `dist-pill` on each row ("12 pts", with title "Distance from you on the full −100…100 scale") when `you` exists.
- Rows show the rank number (§6A.9), the company name, "Makes your X" when it is one of the reader's, both scores, and the dollars line.
- **Dropped:** the "Only companies behind my products" checkbox, and the centre caveat note.
- **Marking (D11).** The per-row button is a **toggle**, not a momentary locate:
  `aria-label="Mark {name} on the map"`, `aria-pressed`, and the row's dot is drawn
  marked while pressed. Marking is **persisted in `localStorage`**:
  - Key: `corpoethics.map.marked.v1:{profileId}` — **per report**, so two reports do not
    share marks. With no `?report`, marks are session-only and not persisted.
  - Value: an array of the `entity_id`s the reader **explicitly marked**. Never write
    the reader's own companies, the `?company` highlight or anything else implicit —
    only what was clicked.
  - Reading is best-effort: wrap in try/catch and render correctly when storage is
    unavailable or holds junk. Drop ids that are not in the current field.
  - Marks are a local convenience, so they are **not** in the URL and are never sent
    to the server.
- Hovering a row highlights its dot (`onHover` callback). Clicking the row's locate
  affordance also calls `centreOn` when the company is outside the window.
- **Selecting from the plot (revised).** Clicking a dot toggles the same mark, so the
  plot and the sidebar's button drive one piece of state. A pan ends in a click too, so
  the press only counts when the pointer moved less than 5px. Clicks on the reader's own
  companies and on the `?company` highlight are ignored: those marks are already drawn.
  A selected dot is filled solid `--orange` at full opacity with an `--orange` ring at
  `r + 5`, and keeps that fill under the cursor so hover never reads as "nothing is
  selected here". Click is a shortcut, not a route: the sidebar's Mark button stays the
  keyboard and screen-reader way in.

- **Mobile (`< 900px`, added in [`spec-v5.md`](spec-v5.md)):** on the SVG `/map`, the
  company list becomes a collapsible/expandable bottom sheet, and touch input uses
  tap-to-select with a 22 px screen-space hit area (indexed on a spatial grid), a tap
  picker for crowded spots (with "Zoom in here to see all N" past six hits), and a docked
  selection card for companies or "You".

### `PlotFrame.svelte`
Contains the heading, legend, zoom row, y-ticks, x-ticks and axis captions, and renders the plot through a `plot` snippet. It takes `bounds`, `view`, `maxZoom`, `bind:showSd`, `hasYou`, `hasMine`, `highlightName`, and the zoom callbacks.
- **Legend:** You, Your companies, the highlighted company's name, and "Companies, sized by PAC dollars". Show the first three only when they apply. The swatches must have an explicit size (§11) — the live ones are invisible. **Dropped:** "Where most sit" and the "Uncertainty" toggle.

---

## 8. The renderer experiment — `/map/canvas` and `/map/wasm`

### 8.1 The question it answers
Does a canvas plot drawn by WASM feel noticeably smoother when panning and zooming than the DOM plot (453 absolutely-positioned spans whose `left`/`top` styles are rewritten every frame), and is that worth giving up CSS styling inside the plot?

**`/map/canvas` is built up front, not conditionally** (D9). At 455 points most of any
gain comes from **canvas vs retained-mode**, not from **WASM vs JS**, so without the
TypeScript control the comparison cannot separate the two. It also shares the Rust
crate's draw order and sizes, which is the cheapest way to check the Rust port draws
the same picture.

Note the baseline has changed: `/map` is now SVG, not 455 positioned divs, so it starts
far closer to canvas than the original framing assumed. A plausible outcome is that all
three are fine and the simplest wins.

### 8.2 Page — `routes/map/wasm/+page.svelte`
- Same loader, `ReportBanner`, highlight notes, `PlotFrame`, `CompanySidebar`, footnote and gestures as `/map`. Parity is the point.
- Inside the plot box: a `<canvas>` filling the box, plus a **DOM overlay** for text only (company labels, the "You" pill, the `.pin-ring`/`.pin-mono` tag, corner counts and the tooltip), positioned in % from the current bounds. Text stays in the house typefaces and styles; only the marks move to canvas. This hybrid is what keeps the UI cost small, and it is deliberate.
- Testids: `data-testid="wasm-alignment-plot"` on the plot box and `data-testid="wasm-canvas"` on the canvas.
- **Loading:** initialise WASM in `onMount` (browser only). Until it's ready, the box shows "Loading the WebAssembly renderer…". If it fails, show the error and a link to `/map`.
- Import the module the standard wasm-pack way, served same-origin (constraint: no external requests):
  ```ts
  const mod = await import('$lib/wasm/alignment-map/alignment_map.js');
  const { default: wasmUrl } = await import('$lib/wasm/alignment-map/alignment_map_bg.wasm?url');
  await mod.default({ module_or_path: wasmUrl });
  ```
- **Colours:** read the theme variables with `getComputedStyle(document.documentElement)` and pass them in with `set_color(name, value)`. **Never hard-code hex values in Rust.**
- **Render loop:** each state change (gesture, hover, data, resize, `showSd`) calls `schedule()`, which coalesces into one `requestAnimationFrame` → `renderer.render()` → a sync of `bounds`/`view` into Svelte state so `PlotFrame` and the overlay update. Nothing renders when there's no change.
- `ResizeObserver` on the plot box → `renderer.resize(w, h, devicePixelRatio)`.
- **Hover:** `pointermove` on the canvas (when not dragging) → `renderer.hit(x, y)` → active index → tooltip.
- **Input:** `attachGestures(plotBox, …)`, whose callbacks call the renderer.
- Add a link in the page head, "Compare with the standard map →", pointing to `/map` with the same query string.

### 8.3 Rust crate — `web/wasm/alignment-map`
- **Dependencies:** `wasm-bindgen`, `js-sys`, and `web-sys` with features `CanvasRenderingContext2d` and `HtmlCanvasElement`. Release profile: `opt-level = "s"`, `lto = true`, `codegen-units = 1`, `panic = "abort"`.
- **`src/view.rs`:** a pure-Rust mirror of §4 (fit, max zoom, clamp with snap, view bounds, zoom at point, pan in pixels, centre on), with **native unit tests** (`cargo test`) covering:
  - fit padding
  - max zoom covering −100…100
  - pan clamped to slack (and no slack at zoom ≥ 1)
  - zoom-at keeping the point under the cursor fixed
  - drag right moving the window left
- **`src/lib.rs`:** `#[wasm_bindgen] pub struct MapRenderer`, which owns the canvas, the 2D context, the points, the view and the colours:
  ```
  new(canvas) -> Result<MapRenderer, JsValue>
  set_points(xs: &[f64], ys: &[f64], sdx: &[f64], sdy: &[f64], dollars: &[f64], flags: &[u8])   // flags: 1 = mine, 2 = highlighted
  set_you(x, y) / clear_you()
  set_color(name: &str, value: &str)
  resize(w, h, dpr)
  zoom_in() / zoom_out() / fit() / zoom_at(factor, fx, fy) / pan_pixels(dx, dy) / centre_on(x, y)
  zoom() / can_pan() / max_zoom() / bounds() -> Vec<f64>   // [x0, x1, y0, y1]
  hit(px, py) -> i32        // index into points, -2 for "you", -1 for nothing; topmost first: you, highlight, mine, then field in reverse draw order
  set_active(i32) / set_show_sd(bool)
  render()
  ```
- **`render()`** draws the same marks as §6, in the same order, with the same sizes and colours: the half-of-companies contour, round-tick gridlines and true zero, multiply-blended field dots (§6A.3), SD ellipses (using `ellipse`), the dashed ellipse for the highlight (`set_line_dash`), field dots (hollow when outside), diamonds for the reader's companies, the highlight ring and core, and the you target. Text is **not** drawn on canvas; the overlay handles it.
- Use the `set_fill_style_str` / `set_stroke_style_str` setters (web-sys ≥ 0.3.72); the `JsValue` versions are deprecated.
- Apply DPR with `set_transform(dpr, 0, 0, dpr, 0, 0)` at the start of each frame, and set the canvas's `width`/`height` attributes to CSS size × dpr in `resize`.

### 8.4 Keeping the two implementations in step
The view math now exists twice (`model.ts` and `view.rs`). Add a comment at the top of each pointing to the other. Add one Vitest test that checks `model.ts` against the same cases as the Rust tests, so a change to one without the other fails CI.

### 8.5 Build
- Add an npm script `"build:wasm": "wasm-pack build wasm/alignment-map --release --target web --out-dir ../../src/lib/wasm/alignment-map"`, and run it before `vite build` (as a `prebuild` hook or in CI).
- **Decided: commit the generated `src/lib/wasm/alignment-map/` output.** `fedora` has
  no Rust toolchain and builds the site; committing the artefact keeps `npm run build`
  working there with no new dependency, and the output is small. `build:wasm` stays a
  manual step for whoever changes the Rust, and the README must say that regenerating
  and committing it is part of that change. Do **not** wire it into `prebuild`.
- Check that the `.wasm` file is served with `Content-Type: application/wasm` through the Cloudflare Tunnel. If it isn't, streaming instantiation fails and wasm-bindgen falls back to a slower path.

### 8.6 How to decide
Add a development-only perf overlay behind `?perf=1` on **both** `/map` and `/map/wasm` showing frame time (p50/p95) over the last 120 frames while interacting, plus the count of long tasks (`PerformanceObserver`, `longtask`).

Measure each scenario on all three routes, on a desktop browser and a mid-range Android phone (Chrome remote devtools), at 1× and with 4× CPU throttling:

1. Continuous drag-pan for 5 seconds at zoom 0.3.
2. Continuous pinch or ctrl-wheel zoom from fit to 0.2 and back.
3. The same as 1 with Uncertainty ellipses on (453 extra shapes).
4. Initial load: time to first plotted frame, and the size of JS + `.wasm` transferred.

Write the results into `docs/map-renderer-comparison.md` as a table, with one paragraph each on:
- **Feel:** subjective, from Austin.
- **UI cost:** anything the canvas version lost: CSS hover states, crisp text, DOM testids per dot, dev-tools inspectability.
- **Recommendation**, using these thresholds:
  - **Keep SVG** if its p95 stays under 16.7ms on the phone with throttling. It is the
    only one of the three that keeps CSS hover, per-dot testids and inspectability.
  - **Switch to `/map/canvas`** if SVG misses that budget and canvas meets it.
  - **Keep `/map/wasm`** only if it beats canvas-in-TS by a margin that is actually
    noticeable in use — not merely measurable. It carries a Rust toolchain, a second
    copy of the view maths, and a committed build artefact; that price needs earning.

---

## 9. Tests (Playwright)

**Keep passing on `/map`, unchanged:**
- `data-testid="public-alignment-plot"`
- `map-dot-{entity_id}`
- `map-highlight` / `map-highlight-missing`
- `map-company-list`
- exactly one `.pin-ring` and one `.pin-mono` holding the two-character monogram
- buttons named "Zoom in", "Zoom out", "Fit to data" (fit has `aria-pressed`)
- `.pannable` present only when zoomed in
- ~~the three note strings~~ — the note is gone (§6A.5); zoom state is asserted on the fit button's `aria-pressed` and on `data-x0`
- the drag test, **updated per §6A.4** (check the tick position or `data-x0`, not the label text)

**Add:**
- `/r/<id>/map` returns 301 to `/map?report=<id>`.
- With a fixture report: `map-dot-you` is visible, the reader's placed companies have class `mine`, and "Back to your report" links to `/r/<id>`.
- A fixture report with **zero placed companies**: the page renders, the you dot is present, the "← Back to your report" link is on the eyebrow row (`map-report`), and the "Closest to you" sort is selected with distance pills. "View without your report" must be absent (`toHaveCount(0)`).
- `?report=not-a-uuid` gives `map-report-missing`, and the plot still renders.
- `?report=…` sets the response header `cache-control: private, max-age=300, stale-while-revalidate=3600` (never `public`) and renders `<meta name="robots" content="noindex">`.
- `?report=…&company=…` gives both a you dot and a pin ring.
- Ctrl+wheel over the plot leaves the fit button unpressed (it used to assert the scale note) and leaves `window.scrollY` unchanged.
- Keyboard: focus the plot, press `+`, then `ArrowRight`, and check the first tick label changes; press `0` and check fit is pressed.
- At 390px wide, there is no horizontal page scroll, with and without a report.
- Marking (D11): toggle a row's mark, reload with the same `?report`, and the mark is
  still set; load the same URL with a **different** `?report` and it is not; the
  reader's own companies are not written to storage. Also click a **field dot** on the
  plot: it gains the `marked` class, storage grows by one, and clicking it again clears
  both.
- `?company=<brand slug>` highlights the brand's parent, with the "is owned by" note, and `map-highlight-missing` is absent; the company page's link points at the parent's slug and names it.
- Axis reorientation (§3A): a known company's sign matches the new convention — with
  live data, a company whose PAC money favours lower corporate taxes sits **left** of
  zero, not right.
- `/map/canvas` and `/map/wasm`: the canvas is visible after load, the zoom buttons
  work, `map-tooltip` appears when hovering a known dot's coordinates, and neither page
  logs a console error.

**Delete:** the `/r/[id]/map` specs for the square plot, list-panel/chart-column height parity, link lines, product filter, and `map-own-head`/`map-nearest`. Also delete the Uncertainty-toggle assertion on `/map`, since the toggle is gone (§6A.3).

---

## 10. Constraints carried over

- **Svelte 5 runes only** (`$state`, `$derived`, `$derived.by`, `$props`, `$bindable`, `$effect`). No `export let`, stores or `$:`.
- **No external requests.** No CDNs, fonts, logos or favicons. The WASM module and its JS glue are served from the same origin.
- One theme only: use `theme.css` variables and no `prefers-color-scheme`. House style: thick ink borders, hard offset shadows, pills, no gradients.
- Server loads stay in `+page.server.ts`, and a failed report load never fails the page.
- Responsive down to 390px with no horizontal page scroll.
- The footnote about PAC eligibility stays word for word.

## 11. Bugs in the current `/map` to make sure are gone
- **Zoom buttons:** a stray `.zoom-group,` selector gives the button group the 38×38 bordered box of a single button.
- **Legend:** `.lg-size` and `.lg-shade` have no width or height, so they're invisible.
- **`.plot-col`** is defined twice.
- **Zero line** sits at the tick nearest zero, not at true 0 (§4).
- **`maxZoom`** uses `100 − |c|` (§4).
- **Possible passive wheel listener** (§5).

## 12. Out of scope
- Fixing the swap suggestions in the backend.
- Changing how positions are computed, or calibrating the reader's scale against the company scale. This is worth a separate investigation: four answers per axis vs. roll-call votes may not share a zero.
- ~~A mobile-specific layout beyond "works at 390px".~~ **Superseded by [`spec-v5.md`](spec-v5.md)**, which specifies the mobile layout (< 900 px) implemented on the SVG `/map` (full-width plot card, transient axis labels, touch tap-to-select/picker/docked card, and bottom-sheet company list).

## 12A. Order of work

Ship in three passes, each independently verifiable, so a regression is easy to bisect:

1. **Reorientation (§3A).** Seed flip, recompute, null the stored positions, update the
   captions on the maps as they stand today. Deploy and confirm known companies land
   where they should before anything else moves.
2. **The merged SVG `/map` (§3–§7).** The redirect, shared components, gestures, the
   §6A fixes and the test suite in §9.
3. **The renderer experiment (§8).** `/map/canvas`, then `/map/wasm`, then the
   comparison document.

Pass 1 is the only one that touches the backend or migrates data; passes 2 and 3 are
frontend-only.

## 13. Done when
- [ ] Axes are reoriented end to end: seed flipped, `company_political_positions` recomputed, `profiles.political_position` nulled, captions updated, and a known company verified on the live site.
- [ ] `/map`, `/map?company=…`, `/map?report=…` and the combination all render, and the Playwright suite in §9 passes.
- [ ] `/r/<id>/map` redirects.
- [ ] `cargo test` passes in `web/wasm/alignment-map`; `npm run build:wasm && npm run build` succeeds.
- [ ] `/map/canvas` and `/map/wasm` each match `/map` on every control and mark listed in §6, and the perf overlay works on all three.
- [ ] `docs/map-renderer-comparison.md` exists with measurements and a recommendation.
