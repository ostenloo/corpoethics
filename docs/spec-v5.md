# Corpoethics mobile design spec

Dec 13, 2026 · @Austin

## Summary and scope

Make every corpoethics page work well on a phone (390 px wide). The desktop design stays as it is, with the specified updates to the Your reports rename and removal rows. The design is in the mockup canvas [Corpoethics mobile redesign](https://claude.ai/artifact/M3v5SDKRJ8A4A4i1ZcDUCk). Where this spec and the canvas disagree, this spec wins.

**For:** a coding agent working in the corpoethics SvelteKit 2 / Svelte 5 app (`web/`).

**Covers:** the header and menu, home, the six quiz steps, the alignment map (`/map`, including `?report=`), and Your reports. Report, company and search pages are out of scope beyond "no horizontal scroll at 390 px".

**Read first:** `src/lib/theme.css`, the site header component, `routes/+page.svelte`, the quiz routes, `routes/map/+page.svelte`, the Your reports popover, and the existing alignment map spec ([`docs/spec-v4.md`](spec-v4.md)).

**Changes to the alignment map spec:**

- It listed a mobile-specific layout as out of scope (§12). This spec adds one.
- It required the four axis labels and their examples to stay visible at every width (§6C, §6D). On mobile the labels now appear only while the reader is moving the map, and the examples are not shown (see Alignment map).
- The "View without your report" link has already been removed. Preserve the existing response headers and `noindex` for `?report=`. Report maps keep `Cache-Control: private, max-age=300, stale-while-revalidate=3600`.
- Implement the mobile changes on the existing SVG `/map`.

**Constraints carried over:**

- Svelte 5 runes only. No new dependencies, no external requests, no CDN fonts.
- Use `theme.css` variables; add no new colours. One theme only.
- Preserve the desktop appearance at 900 px and wider, with the specified Your reports row updates. Do mobile work in `@media (max-width: 899px)` blocks or in components that only render below that width.
- No horizontal page scroll at 390 px on any page.
- Every tap target is at least 44 × 44 px, even when the visible control is smaller.

## Global layout

Below 900 px the header becomes one row and every other nav item moves into a full-screen menu.

**Breakpoint:** one breakpoint at 900 px. Design and test at 390 × 844; check 360 and 430 wide too.

**Visual style:** unchanged from desktop. Keep the paper background with its dot texture, Fraunces 800 headings, DM Sans body text, cards with a 2 px `--ink` border, 18–20 px radius and a 4 px `--mustard` offset shadow, the primary button in `--orange` with a 2 px ink border and a 3 px ink shadow, and the secondary button in `--card` with a 1.5 px `--control` border.

### Header (below 900 px)

- One row, 10 px vertical padding: the sun logo and the "corpoethics" wordmark (21 px) on the left; on the right, the page's one header action (see below) and a 44 px menu button.
- Keep the 3 px ink border plus the mustard and orange stripes under it.
- Header actions by page: home shows a small "Take the quiz" primary button (40 px tall, 14 px text). Every other page shows only the menu button.
- Remove "Your reports", "Alignment map", "How scores work" and "Sources" from the mobile header. Remove the desktop Your reports popover on mobile (it is clipped off-screen today).
- **Saved-reports badge:** when the visitor has one or more reports saved on this device, the menu button shows a count badge: 18 px tall, `--orange` fill, `--orange-ink` text, 11 px/700, a 2 px `--paper` border, top-right of the icon. The button's `aria-label` becomes "Open menu, N saved reports". No reports, no badge.

### Menu (below 900 px)

A full-screen panel on `--paper`, opened by the menu button, with the same header row whose right side is a 44 px round close button on `--fill`.

1. Rows, 58 px tall, 18 px/500 DM Sans, a 1.5 px `--line` divider and a chevron: **Your reports** (with the same count badge; opens Your reports), **Alignment map** (with the existing crosshair icon), **How scores work**, **Sources**.
2. A full-width "Take the quiz" primary button, 52 px tall.
3. The "No account. Your report lives at a private link." line with the link icon.
4. The site footer text on `--fill` with a 3 px ink top border.

Trap focus inside the menu while it's open, close it on `Esc` and on any navigation, and return focus to the menu button. Lock page scroll behind it.

### Bottom action bars

On quiz steps the Back and Continue buttons sit in a bar fixed to the bottom of the viewport: `--paper` background, a 1.5 px `--line` top border, 12 px top padding and 26 px plus `env(safe-area-inset-bottom)` bottom padding. Back is a secondary button; the main action is a primary button that fills the remaining width. Add bottom padding to the page so the bar never covers content.

### Tap targets

Every button, link, chip and toggle has a hit area of at least 44 × 44 px. When the visible control is smaller (zoom buttons, icon buttons), extend the hit area with padding or a transparent `::before`, not by enlarging the visible shape.

## Home

On mobile the home page is only the headline and the search; everything else is hidden below 900 px.

**Shown:**

- The H1 "Know who’s behind the brands you buy." at 44 px Fraunces 800, line height 1.04, with the 3 px `--mustard` text shadow.
- The search bar: 60 px tall, `--card`, 2 px ink border, 16 px radius, 4 px mustard shadow; a search icon, the input (17 px, placeholder "A brand or company", so it isn't cut off), and the orange "Search" button (44 px tall). Keep the visible label for screen readers only.
- The "Try:" chips in one row that scrolls sideways (no visible scrollbar), each 40 px tall with a 1.5 px `--control` border.
- Centre the headline and search block vertically in the space under the header, nudged above centre (about 110 px of bottom padding), so the search sits in thumb reach.

**Hidden below 900 px:** the eyebrow line, the lead paragraph, the "Who really owns it?" carousel, How it works, Built on public records, the quiz call-to-action card, the home-page Your reports section and the footer links that the menu already has.

**Returning visitors:** no extra home content. The only sign of saved reports is the badge on the menu button.

## Quiz

On mobile the values and politics steps show one question per screen; the other steps keep their desktop content, stacked in one column. The question lists, answers, validation and stored data do not change.

### Step bar (all steps)

Keep the five 4 px bars in a 5-column grid with 6 px gaps (done `--ink`, current `--orange-2`, upcoming `--line`). Replace the five labels under them with one line: "Step 2 of 5 · **Politics**" (13 px, `--muted`, the step name in `--ink` 600). Keep the bars clickable for steps already reached.

### Start (`/quiz`)

1. Eyebrow, then the H1 "Who’s really behind the stuff you buy?" at 38 px with the mustard text shadow, the lead paragraph, and the "No account" line.
2. The setup card full width below it (not beside it): "What do you want to compare?" mode pills (64 px tall, 32 px radius, radio ring; selected = `--selected-soft` with an ink border), then "How long?" with the three length cards in one row (each about 108 px wide), then a full-width "Start the quiz" primary button inside the card.

### Values and politics questions

Show one question at a time instead of the desktop table of rows.

- **Layout, top to bottom:** the H1 ("How much does it matter to you if a company…" or "Where do you stand?", 28 px); a card (2 px ink border, mustard shadow) holding the counter "Question 3 of 8 · 2 answered" (12 px uppercase `--muted`), the question (18 px/600) and its topic (13 px `--muted`); the answers as a vertical stack of full-width pills; the helper sentence (13.5 px `--muted`).
- **Answer pills:** 46 px tall, 999 px radius, `--card` with a 1.5 px `--control` border, 15 px/600, 8 px apart. Selected = `--ink` fill, `--card` text and a mustard check icon. "Skip" on politics uses a dashed border.
- **Bottom bar:** Back (goes to the previous question; on question 1, to the previous step) and Next. Next stays disabled, drawn with a 2 px dashed `--line` border and muted text, until the question is answered. On the last question Next becomes "Continue" and goes to the next step.
- Tapping an answer selects it but does not advance; the reader taps Next. Keep answers when moving back and forth.
- Deep-link support: `/quiz?step=values&q=3` opens values question 3, and `/quiz?step=politics&q=3` opens politics question 3. A bare `?q=3` uses the saved draft's current step if it is Values or Politics. With no saved question step, open Quiz setup. Ignore out-of-range question numbers. The browser back button moves between questions.

### Your stuff

Stack the desktop's two columns: the "Add a brand or product" search, the category chips in a sideways-scrolling row (44 px tall), the matches card, then "Your list". In each list item, show the four usage buttons (Daily, Weekly, Monthly, Rarely) in one row with equal widths, each 44 px tall. Bottom bar: Back and "Check my list".

### Check

Stack the matched items (check icon, name, "Owner · Used weekly", Change), then the "Your answers" card below them (not in a side column), with its Quiz setup, Values, Politics and Your list sections and their edit links. Bottom bar: Back and "See my report".

### Report ready

One full-width card, unchanged in content: the olive check, "Your report is ready", the "Saved on this device" chip, the text, then each link field stacked above its full-width copy button ("Copy share link" ink-filled, "Copy private edit link" secondary), the deletion note and "Open my report". The link fields are read-only and select all on tap.

## Alignment map

On mobile the map fills the width, its labels appear only while the reader moves it, companies are chosen by tapping with a forgiving hit area, and the company list becomes a bottom sheet. Data, scales, marks and colours follow the alignment map spec unchanged.

The mobile plot can pan at 100% zoom. Dragging moves the visible window within the full −100 to +100 score range at the same zoom. Fit to data returns the plot to its original position. Swipes outside the plot scroll the page.

### Page head

- Eyebrow "Alignment map · 455 companies" (13 px, uppercase, `--orange`). No H1 on mobile.
- With a report: "← Back to your report" as a bold underlined text link (16 px/700, 2 px underline, 4 px offset), linking to `/r/{id}`. Keep its testid. Do not show "View without your report" on mobile.
- Without a report: the existing "Take the quiz to add your dot →" link in the same place.

### Plot card

The card spans the screen with 12 px side margins (2 px ink border, 20 px radius, mustard shadow, 14 px / 12 px padding). Top to bottom:

1. **Legend:** You, Your companies, "Companies, sized by PAC dollars"; wraps to two lines.
2. **Zoom row (desktop style, smaller):** "Zoom" (13 px `--ink-2`), then −, +, fit as 30 × 30 visible buttons, 9 px radius, 1.5 px `--line` border, transparent, 13 px `--muted` icons, 8 px apart, then the readout ("100%"). Fit, when pressed, gets `--fill` and a `--control` border. Each button keeps a 44 px hit area.
3. **Plot:** a 28 px y-tick column plus the plot box (fills the rest, 330 px tall, 1.5 px `--line` border, 10 px radius). No zoom controls or permanent labels inside it.
4. **X ticks**, then one centred key line: "↕ Personal choices   ↔ Economy" (12.5 px/600, `--ink-2`).

Remove on mobile: the plot title, the honesty-note row (keep its text in the `title` of the zoom readout), and the axis examples ("What do the axes mean?").

### Axis labels: only while moving the map

Four labels sit inside the plot's edges as chips (11.5 px/700 `--ink-2`, `--card` at 94% opacity, 1 px `--line` border, 999 px radius):

| Edge | Text | Orientation |
| --- | --- | --- |
| Top, centred | ↑ More government in personal choices | Horizontal |
| Bottom, centred | ↓ Less government in personal choices | Horizontal |
| Left, centred | ← Less government in the economy | Vertical, reading bottom to top |
| Right, centred | More government in the economy → | Vertical, reading top to bottom |

- Vertical labels use `writing-mode: vertical-rl`; the left one is also rotated 180°. Draw the arrows as inline SVG at the bottom end of each vertical label so they still point left and right.
- Hidden at rest. Show them (150 ms fade) on any pan, pinch, wheel, drag, zoom-button press or arrow key, and hide them 1.5 s after the last one. With `prefers-reduced-motion`, skip the fade.
- The selected-company card (below) stays visible while labels show. The plot's `aria-label` still names both axes and their direction.

### Tapping companies

Dots are 4–30 px and packed tightly, so a tap must not need to land exactly on a dot. Touch uses tap-to-select with a forgiving radius and a picker for crowded spots; mouse keeps the desktop hover tooltip.

1. **What counts as a tap:** a touch that ends within 300 ms and moves less than 8 px, with one finger. Pans and pinches never select. No double-tap zoom, so there is no tap delay.
2. **Hit area:** collect every dot whose edge is within 22 px (CSS px, screen space) of the touch point. This gives each dot an effective 44 px target. Include the You mark and edge-pinned hollow rings. Build a grid index of dot screen positions and rebuild it when the view changes, so a tap stays fast with 455 dots.
3. **Zero hits:** clear the selection.
4. **One hit:** select the company or the You mark.
5. **Two to six hits:** open the **tap picker**: a small card anchored above the touch point (flipped below near the top edge), listing the companies nearest first, each a 48 px row with the name, "Economy −12 · choices +18" and "$310K". When You is within the tap radius, put it first with its olive dot. Tapping a row selects that company or You. While the picker is open, the candidate dots get a 2 px `--ink` ring. Tapping outside closes it.
6. **More than six hits:** the picker shows six rows, with You first when in range and the remaining rows filled by the nearest companies. A "Zoom in here to see all N" button zooms ×2.5 about the touch point and closes the picker.
7. **Selected company card:** docked at the bottom of the plot card (never floating over the dots, never off-screen). It shows the name (links to `/e/{slug}`), "Makes your X" when relevant, scores, "$1.3M to 11 lawmakers", "N points from you" with a report, a Mark toggle (same state as the list's mark button), "Open company →", and a 44 px close button. The selected dot gets a 2.5 px `--ink` ring and is drawn on top.
8. Selection survives pan and zoom. If the selected dot leaves the view, the card adds "Show on map", which calls `centreOn`. Tapping a hollow edge ring selects that company the same way.
9. Announce the selection in an `aria-live="polite"` region. The company list stays the full keyboard and screen-reader route to every company.
10. On touch devices, raise the minimum dot diameter from 4 px to 6 px. Desktop sizes don't change.

**You card:** Tapping You directly or selecting it in the picker opens a compact card titled "You" with the reader's Economy and choices scores and a "Back to your report" link. The card has no Mark button, distance or company link.

### Company list as a bottom sheet

- **Collapsed:** a sheet fixed to the bottom (`--card`, 2 px ink top border, 22 px top radius, a 4 px mustard shadow upward) with a drag handle, "Companies" (Fraunces 22 px), "455 companies · 2 of yours" and a "Show list" pill. Pad the page so the sheet never covers the plot card.
- **Expanded:** drag up or tap "Show list". It covers the screen from about 150 px below the top, and the map behind dims with a `rgba(59,42,30,0.25)` scrim. Inside: "Companies", the hint "Tap the target to mark one on the map", a "Map" pill to collapse, then the existing sidebar content (search, "Sort by" pill, rows, PAC footnote), scrolling inside the sheet.
- **Rows:** rank number, name link, "Makes your X" (in `--orange`), scores, dollars, the distance pill and the mark button (32 px visible, 44 px hit area). Rows for the reader's companies get `--selected-soft`.
- Tapping a row's name opens the company page. Tapping elsewhere on the row collapses the sheet, centres on that company and selects it.
- Close the sheet by dragging down, tapping the scrim, the Map pill or `Esc`. Trap focus while it's expanded.

## Your reports

On mobile, Your reports opens from the menu as a bottom sheet with the same content and behaviour as the desktop popover.

- **Opening:** the "Your reports" row in the menu. Opening it closes the menu. The rest of the page dims behind it (`rgba(59,42,30,0.35)`).
- **Sheet:** `--card`, 2 px ink top border, 22 px top radius, a 4 px mustard shadow upward, and the popover's 5 px mustard and orange stripes along the top. Header: "Your reports" (Fraunces 24 px) over "Saved on this device" (13 px `--muted`), and a 44 px close button on `--fill`.
- **Rows:** one card per report (`--card`, 1.5 px `--line` border, 16 px radius), a fixed 68 px tall. The name (15 px/600) and "Values and Politics · Today" (13 px) link to the report; each stays on one line and truncates with an ellipsis, so a long name never makes a row taller. A rename (pencil) and a remove (trash) icon button sit on the right, each 44 × 44. The list scrolls inside the sheet past about four rows.
- **Rename:** also in place at the same 68 px height. The row turns `--selected-soft` with a 1.5 px ink border (same width as the normal border). The name and date line become one 44 px text field (`aria-label="Rename report"`, 15 px, `--card`, 1.5 px `--control` border); the pencil and trash become a check icon (save) and a × icon (cancel) on transparent 44 × 44 buttons, with a soft tint on hover. No separate "Rename report" label line. `Enter` saves and `Esc` cancels. Focus the field and select its text on open. **Desktop popover: same change.**
- **Remove:** the confirmation replaces the row's contents in place, at the same 68 px height, so nothing in the list moves. The row turns `--selected-soft` (border in the same colour, so its size doesn't change) and shows, left, "Remove from device?" (15 px/600) over "Its link still works." (13 px `--ink-2`); right, where the pencil and trash were, a "Remove" button (`--rust` fill, `--orange-ink` text, 2 px ink border, 40 px tall) then an outlined "Keep it" button. The group's `aria-label` names the report ("Remove {name} from this device?"). Move focus to "Keep it" when it opens; `Esc` cancels. **Make the same change to the desktop Your reports popover**, replacing its taller panel, so both match.
- After removing the last report, show "No reports saved on this device yet." and remove the menu badge.
- **Footer link:** "+ Take a new quiz" in `--orange`, 44 px tall.
- Close by dragging down, tapping the scrim, the close button or `Esc`; return focus to the menu button. Trap focus while open.

## Tests and done when

Run the Playwright suite at 390 × 844 with touch emulation (`hasTouch: true, isMobile: true`) as well as at desktop width. In the existing desktop tests, update only the saved-report rename field assertions to `aria-label="Rename report"` and the removal confirmation assertions to "Remove from device?" and "Its link still works.", with "Remove" and "Keep it".

**Add these mobile tests:**

- **No sideways scroll:** on `/`, `/quiz`, every quiz step, `/map`, `/map?report=…` and the report page, `document.documentElement.scrollWidth <= 390`.
- **Tap targets:** every visible button, link and input has a bounding box (including its hit area) of at least 44 × 44.
- **Header and menu:** the header shows only the logo, the page action and the menu button; the menu opens, traps focus, closes on `Esc`, and lists Your reports, Alignment map, How scores work and Sources. With a saved report, the menu button's `aria-label` includes "1 saved report" and the badge is visible; without one there's no badge.
- **Home:** only the H1, the search and the Try chips are visible; the carousel and How it works are not.
- **Quiz:** values and politics show one question at a time; Next is disabled until an answer is picked; Back keeps answers; the last question's button reads "Continue" and goes to the next step. Explicit step links open question 3, bare `?q=3` uses a saved question step or opens Quiz setup, and out-of-range question numbers are ignored. The bottom bar never covers the last element on the page.
- **Map labels:** the four axis labels are hidden at rest, visible during a touch pan, and hidden again 1.5 s after it ends.
- **Map tapping:** a tap 15 px from an isolated dot selects it and shows `map-company-card`; a tap where three dots are within 22 px shows `map-tap-picker` with three rows; a tap in empty space clears the selection; a one-finger pan of 40 px selects nothing; with more than six candidates the picker offers "Zoom in here", and pressing it raises the zoom readout. Tapping You directly opens its scores card. In a crowded tap that includes You, it appears first and opens the same card.
- **Map sheet:** the collapsed sheet shows the company count; "Show list" expands it; tapping a row (not its name) collapses the sheet and selects that company on the map.
- **Your reports:** rename saves on `Enter` and cancels on `Esc`; remove shows the confirmation with "Remove" and "Keep it"; a row's height is identical in its normal, renaming and removing states (on mobile and desktop); removing the last report shows the empty message and removes the badge.

**Done when:**

- [ ] Every page in scope matches the mockup canvas at 390 px, within the details above.
- [ ] Compare desktop screenshots at 1280 px. Visual changes are limited to the specified Your reports rename and removal rows.
- [ ] All new and existing Playwright tests pass at both widths.
- [ ] Tested by hand on a real iPhone (Safari) and a mid-range Android phone (Chrome): menu, quiz, map tapping and pinch, Your reports.
- [ ] [The alignment map spec](spec-v4.md) is updated to reflect the mobile layout, transient axis labels, and existing report-map link and caching behavior.
