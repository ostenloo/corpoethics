import { test, expect, type Page } from '@playwright/test';

const FIXTURE_PLACED = 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa';
const FIXTURE_CROWDED_YOU = 'cccccccc-3333-4333-8333-cccccccccccc';
const ISOLATED_ID = '44444444-4444-4444-8444-444444444444'; // Lumen Devices at (-30, 25)
const CLUSTER3_ID = '70000001-0000-4000-8000-000000000001'; // 3-dot cluster at (-40, -30)
const DENSE7_ID = '80000001-0000-4000-8000-000000000001'; // 7-dot cluster at (40, 35)

async function assertNoSidewaysScroll(page: Page, width: number, label: string) {
	const sw = await page.evaluate(() => document.documentElement.scrollWidth);
	expect(sw, `${label} scrollWidth at ${width}px`).toBeLessThanOrEqual(width);
}

async function assertMinTapTargets(page: Page, label: string) {
	const failures = await page.evaluate(() => {
		const els = Array.from(document.querySelectorAll('button, a, input'));
		const bad: string[] = [];
		for (const el of els) {
			if (el.classList.contains('skip-link')) continue;
			const style = window.getComputedStyle(el);
			if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') continue;
			// Skip elements hidden inside an ancestor with display:none/visibility:hidden or offscreen sr-only
			const rect = el.getBoundingClientRect();
			if (rect.width === 0 || rect.height === 0) continue;
			if (rect.right <= 0 || rect.bottom <= 0) continue;
			if (rect.width < 43.5 || rect.height < 43.5) {
				const text = (el.textContent || el.getAttribute('aria-label') || el.tagName).trim().slice(0, 40);
				bad.push(`${el.tagName.toLowerCase()}[${text}]: ${rect.width.toFixed(1)}x${rect.height.toFixed(1)}`);
			}
		}
		return bad;
	});
	expect(failures, `Tap targets < 44x44 on ${label}`).toEqual([]);
}

async function dispatchTouchPan(
	page: Page,
	x0: number,
	y0: number,
	dx: number,
	dy: number,
	steps = 5
) {
	await page.evaluate(
		({ x0, y0, dx, dy, steps }) => {
			const el = document.querySelector('[data-testid="public-alignment-plot"]')!;
			// WebKit doesn't expose a constructible Touch in this test context.
			const dispatch = (type: string, clientX: number, clientY: number) => {
				const changedTouches = [{ clientX, clientY }];
				const touches = type === 'touchend' ? [] : changedTouches;
				const event = new Event(type, { bubbles: true, cancelable: true });
				el.dispatchEvent(Object.assign(event, { touches, changedTouches }));
			};
			dispatch('touchstart', x0, y0);
			for (let i = 1; i <= steps; i++) {
				dispatch('touchmove', x0 + (dx * i) / steps, y0 + (dy * i) / steps);
			}
			dispatch('touchend', x0 + dx, y0 + dy);
		},
		{ x0, y0, dx, dy, steps }
	);
}

test.describe('Corpoethics mobile redesign (390x844 touch)', () => {
	test.use({
		viewport: { width: 390, height: 844 },
		hasTouch: true,
		isMobile: true
	});

	test('Header and menu: minimal mobile header, focus trap, Esc, and saved-reports badge', async ({
		page
	}) => {
		// Without saved reports: Home shows logo, Take the quiz, and Open menu (no badge)
		await page.goto('/');
		const header = page.locator('header.site-header');
		await expect(header.getByRole('link', { name: 'corpoethics home' })).toBeVisible();
		await expect(header.getByRole('link', { name: 'Take the quiz' })).toBeVisible();
		const menuBtn = header.getByRole('button', { name: 'Open menu' });
		await expect(menuBtn).toBeVisible();
		await expect(header.getByTestId('mobile-reports-badge')).toHaveCount(0);
		await expect(header.getByRole('link', { name: /Alignment map/i })).toBeHidden();
		await expect(header.getByRole('link', { name: 'How scores work' })).toBeHidden();
		await expect(header.getByRole('link', { name: 'Sources' })).toBeHidden();
		await assertMinTapTargets(page, 'home header');

		// Other pages hide Take the quiz in header
		await page.goto('/map');
		await expect(header.getByRole('link', { name: 'Take the quiz' })).toHaveCount(0);
		await expect(header.getByRole('button', { name: 'Open menu' })).toBeVisible();

		// Open menu, check items, verify focus trap, close on Esc
		await header.getByRole('button', { name: 'Open menu' }).tap();
		const menu = page.getByRole('dialog', { name: 'Menu' });
		await expect(menu).toBeVisible();
		await expect(menu.getByRole('button', { name: /Your reports/i })).toBeVisible();
		await expect(menu.getByRole('link', { name: /Alignment map/i })).toBeVisible();
		await expect(menu.getByRole('link', { name: 'How scores work' })).toBeVisible();
		await expect(menu.getByRole('link', { name: 'Sources' })).toBeVisible();
		await assertMinTapTargets(page, 'mobile menu');

		// Focus trap: pressing Shift+Tab from first item stays inside menu
		await expect(menu.getByRole('button', { name: 'Close menu' })).toBeFocused();
		await page.keyboard.press('Shift+Tab');
		const focusedInside = await menu.evaluate((el) => el.contains(document.activeElement));
		expect(focusedInside).toBe(true);
		// Tabbing forward wraps back inside menu
		await page.keyboard.press('Tab');
		await expect(menu.getByRole('button', { name: 'Close menu' })).toBeFocused();

		// Esc closes menu and returns focus to menu button
		await page.keyboard.press('Escape');
		await expect(menu).toHaveCount(0);
		await expect(header.getByRole('button', { name: 'Open menu' })).toBeFocused();

		// With 1 saved report: badge visible and aria-label includes "1 saved report"
		await page.evaluate(() => {
			localStorage.setItem(
				'corpoethics.reports',
				JSON.stringify([
					{
						id: 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa',
						edit_token: 'tok-1',
						created_at: new Date().toISOString(),
						updated_at: new Date().toISOString(),
						mode: 'both',
						length: 'short',
						label: 'Dec 13 · Morningside Coffee'
					}
				])
			);
		});
		await page.goto('/');
		const menuBtnWithBadge = header.getByRole('button', { name: /Open menu, 1 saved report/i });
		await expect(menuBtnWithBadge).toBeVisible();
		await expect(header.getByTestId('mobile-reports-badge')).toHaveText('1');
	});

	test('Home: only H1, search and Try chips are visible on mobile', async ({ page }) => {
		await page.goto('/');
		await page.evaluate(() => {
			localStorage.setItem(
				'corpoethics.reports',
				JSON.stringify([
					{
						id: 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa',
						edit_token: 'tok-1',
						created_at: new Date().toISOString(),
						updated_at: new Date().toISOString(),
						mode: 'both',
						length: 'short',
						label: 'Dec 13 · Morningside Coffee'
					}
				])
			);
		});
		await page.reload();

		await expect(
			page.getByRole('heading', { name: /Know who’s behind the brands you buy/i })
		).toBeVisible();
		const searchInput = page.getByPlaceholder('A brand or company');
		await expect(searchInput).toBeVisible();
		await expect(page.getByRole('button', { name: 'Search' })).toBeVisible();
		await expect(page.locator('.try-row')).toBeVisible();

		// Desktop sections hidden below 900px
		await expect(page.locator('.hero-carousel')).toBeHidden();
		await expect(page.locator('.how-sec')).toBeHidden();
		await expect(page.locator('.records-strip')).toBeHidden();
		await expect(page.locator('.quiz-banner')).toBeHidden();
		await expect(page.locator('.saved-sec')).toBeHidden();

		await assertNoSidewaysScroll(page, 390, 'home');
		await assertMinTapTargets(page, 'home');
	});

	test('Quiz: one question per screen, Next/Back/Continue, deep-links, history, bottom bar & no overflow', async ({
		page
	}) => {
		// 1. Bare ?q=3 with no saved draft opens Quiz setup
		await page.goto('/quiz?q=3');
		await expect(page.getByRole('heading', { name: /Who’s really behind/i })).toBeVisible();
		await assertNoSidewaysScroll(page, 390, 'quiz start');
		await assertMinTapTargets(page, 'quiz start');

		// Pick Both + Short and start
		await page.getByRole('button', { name: /^Values and politics/i }).tap();
		await page.getByRole('button', { name: /^Short/i }).tap();
		await page.getByRole('button', { name: 'Start the quiz' }).tap();

		// Values Q1 of 5
		await expect(page.getByText('Question 1 of 5 · 0 answered')).toBeVisible();
		await expect(page.locator('.mobile-q-card')).toHaveCount(1);
		const nextBtn = page.getByRole('button', { name: 'Next' });
		await expect(nextBtn).toBeDisabled();
		await assertNoSidewaysScroll(page, 390, 'quiz values');
		await assertMinTapTargets(page, 'quiz values');

		// Bottom bar must never cover the last element on the page
		await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
		const helpBox = await page.locator('.mobile-q-help').boundingBox();
		const barBox = await page.locator('.step-footer').boundingBox();
		expect(helpBox!.y + helpBox!.height).toBeLessThanOrEqual(barBox!.y + 1);

		// Tap answer -> selects without advancing, enables Next
		await page.getByRole('button', { name: 'A lot' }).tap();
		await expect(page.getByText('Question 1 of 5 · 1 answered')).toBeVisible();
		await expect(nextBtn).toBeEnabled();
		await nextBtn.tap();

		// Q2 -> pick answer -> Next -> Q3
		await expect(page.getByText('Question 2 of 5 · 1 answered')).toBeVisible();
		await page.getByRole('button', { name: 'Somewhat' }).tap();
		await page.getByRole('button', { name: 'Next' }).tap();
		await expect(page.getByText('Question 3 of 5 · 2 answered')).toBeVisible();

		// Browser Back moves back to Q2 and keeps answer
		await page.goBack();
		await expect(page.getByText('Question 2 of 5 · 2 answered')).toBeVisible();
		await expect(page.getByRole('button', { name: 'Somewhat' })).toHaveAttribute(
			'aria-pressed',
			'true'
		);

		// Bottom-bar Back moves to Q1 and keeps answer
		await page.getByRole('button', { name: 'Back' }).tap();
		await expect(page.getByText('Question 1 of 5 · 2 answered')).toBeVisible();
		await expect(page.getByRole('button', { name: 'A lot' })).toHaveAttribute(
			'aria-pressed',
			'true'
		);

		// Walk through remaining values questions to Q5
		await page.getByRole('button', { name: 'Next' }).tap(); // Q2
		await page.getByRole('button', { name: 'Next' }).tap(); // Q3
		await page.getByRole('button', { name: 'Top priority' }).tap();
		await page.getByRole('button', { name: 'Next' }).tap(); // Q4
		await page.getByRole('button', { name: 'A little' }).tap();
		await page.getByRole('button', { name: 'Next' }).tap(); // Q5

		// Last values question shows "Continue" and moves to Politics
		await expect(page.getByText('Question 5 of 5 · 4 answered')).toBeVisible();
		const contBtn = page.getByRole('button', { name: 'Continue' });
		await expect(contBtn).toBeDisabled();
		await page.getByRole('button', { name: 'Not at all' }).tap();
		await expect(contBtn).toBeEnabled();
		await contBtn.tap();

		// Politics Q1 of 6
		await expect(page.getByRole('heading', { name: 'Where do you stand?' })).toBeVisible();
		await expect(page.getByText('Question 1 of 6 · 0 answered')).toBeVisible();
		await assertNoSidewaysScroll(page, 390, 'quiz politics');
		await assertMinTapTargets(page, 'quiz politics');

		// Bare ?q=3 now uses saved draft step (Politics) and opens Q3
		await page.goto('/quiz?q=3');
		await expect(page.getByRole('heading', { name: 'Where do you stand?' })).toBeVisible();
		await expect(page.getByText('Question 3 of 6')).toBeVisible();

		// Explicit step deep-links
		await page.goto('/quiz?step=values&q=3');
		await expect(page.getByRole('heading', { name: /How much does it matter/i })).toBeVisible();
		await expect(page.getByText('Question 3 of 5')).toBeVisible();

		await page.goto('/quiz?step=politics&q=3');
		await expect(page.getByRole('heading', { name: 'Where do you stand?' })).toBeVisible();
		await expect(page.getByText('Question 3 of 6')).toBeVisible();

		// Out-of-range question numbers are ignored
		await page.goto('/quiz?step=values&q=99');
		await expect(page.getByText('Question 1 of 5')).toBeVisible();
		await page.goto('/quiz?step=politics&q=0');
		await expect(page.getByText('Question 1 of 6')).toBeVisible();

		// Complete all 6 politics statements (5 Agree + 1 Skip)
		for (let i = 0; i < 6; i++) {
			if (i < 5) {
				await page.getByRole('button', { name: 'Agree', exact: true }).tap();
				await page.getByRole('button', { name: 'Next' }).tap();
			} else {
				await page.getByRole('button', { name: 'Skip' }).tap();
				await page.getByRole('button', { name: 'Continue' }).tap();
			}
		}

		// Your stuff step
		await expect(page.getByRole('heading', { name: 'What do you use?' })).toBeVisible();
		await assertNoSidewaysScroll(page, 390, 'quiz stuff');
		await assertMinTapTargets(page, 'quiz stuff');
		await page.getByLabel('Add a brand or product').fill('Morningside');
		await page.getByRole('button', { name: /Add Morningside Coffee/i }).tap();
		await assertMinTapTargets(page, 'quiz stuff with item');

		// Bottom bar never covers last list item
		await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
		const lastItemBox = await page.locator('.item-card').last().boundingBox();
		const stuffBarBox = await page.locator('.step-footer').boundingBox();
		expect(lastItemBox!.y + lastItemBox!.height).toBeLessThanOrEqual(stuffBarBox!.y + 1);

		await page.getByRole('button', { name: 'Check my list' }).tap();

		// Check step
		await expect(page.getByRole('heading', { name: 'Does this look right?' })).toBeVisible();
		await assertNoSidewaysScroll(page, 390, 'quiz check');
		await assertMinTapTargets(page, 'quiz check');
		await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
		const asideBox = await page.locator('.check-aside').boundingBox();
		const checkBarBox = await page.locator('.step-footer').boundingBox();
		expect(asideBox!.y + asideBox!.height).toBeLessThanOrEqual(checkBarBox!.y + 1);

		await page.getByRole('button', { name: 'See my report' }).tap();

		// Done step
		await expect(page.getByRole('heading', { name: 'Your report is ready' })).toBeVisible();
		await assertNoSidewaysScroll(page, 390, 'quiz done');
		await assertMinTapTargets(page, 'quiz done');

		// Open report page and verify no sideways scroll
		await page.getByRole('link', { name: 'Open my report' }).tap();
		await expect(page).toHaveURL(/\/r\/[0-9a-f-]+$/);
		await assertNoSidewaysScroll(page, 390, 'report page');
	});

	test('Map labels: hidden at rest, visible during touch pan, hidden 1.5s after', async ({
		page
	}) => {
		await page.goto(`/map?report=${FIXTURE_PLACED}`);
		const labels = page.getByTestId('map-axis-labels');
		await expect(labels).toBeHidden();
		await expect(page.getByTestId('map-axis-top')).toBeHidden();
		await expect(page.getByTestId('map-axis-bottom')).toBeHidden();
		await expect(page.getByTestId('map-axis-left')).toBeHidden();
		await expect(page.getByTestId('map-axis-right')).toBeHidden();

		const plot = page.getByTestId('public-alignment-plot');
		const fit = page.getByRole('button', { name: 'Fit to data' });
		const zoom = page.locator('.zoom-pct');
		const fitX = await plot.getAttribute('data-x0');
		const fitY = await plot.getAttribute('data-y0');
		const fittedBox = (await plot.boundingBox())!;
		await dispatchTouchPan(
			page, fittedBox.x + fittedBox.width / 2, fittedBox.y + fittedBox.height / 2, -40, 40
		);
		await expect.poll(() => plot.getAttribute('data-x0')).not.toBe(fitX);
		await expect.poll(() => plot.getAttribute('data-y0')).not.toBe(fitY);
		await expect(zoom).toHaveText('100%');
		await expect(fit).toHaveAttribute('aria-pressed', 'false');
		await expect(page.getByTestId('map-company-card')).toHaveCount(0);
		await fit.tap();
		await expect(plot).toHaveAttribute('data-x0', fitX!);
		await expect(plot).toHaveAttribute('data-y0', fitY!);
		await expect(fit).toHaveAttribute('aria-pressed', 'true');

		const zoomIn = page.getByRole('button', { name: 'Zoom in' });
		await zoomIn.tap();
		await zoomIn.tap();
		await zoomIn.tap();
		await expect(zoom).toHaveText('300%');

		const plotBox = (await plot.boundingBox())!;
		await dispatchTouchPan(
			page,
			plotBox.x + plotBox.width / 2,
			plotBox.y + plotBox.height / 2,
			-40,
			0
		);

		await expect(labels).toBeVisible();
		await expect(page.getByTestId('map-axis-top')).toBeVisible();
		await expect(page.getByTestId('map-axis-bottom')).toBeVisible();
		await expect(page.getByTestId('map-axis-left')).toBeVisible();
		await expect(page.getByTestId('map-axis-right')).toBeVisible();

		for (const side of ['left', 'right']) {
			const chip = page.getByTestId(`map-axis-${side}`);
			const arrow = chip.locator('svg');
			await expect(arrow).toHaveCSS('width', '11px');
			await expect(arrow).toHaveCSS('height', '11px');
			expect((await chip.boundingBox())!.width).toBeLessThan(24);
		}

		// Hidden again 1.5s after pan ends (plus 150ms fade)
		await expect(labels).toBeHidden({ timeout: 3000 });
	});

	test('Map tapping: forgiving hit area, tap picker, empty clear, pan no-op, Zoom in here, and You card', async ({
		page
	}) => {
		await page.goto(`/map?report=${FIXTURE_PLACED}`);
		await assertNoSidewaysScroll(page, 390, 'map with report');
		await assertMinTapTargets(page, 'map with report');

		const plot = page.getByTestId('public-alignment-plot');
		const plotBox = (await plot.boundingBox())!;

		// 1. Tap 15px from isolated dot (Lumen Devices) -> selects it and shows map-company-card
		const isoBox = (await plot.getByTestId(`map-dot-${ISOLATED_ID}`).boundingBox())!;
		const isoCx = isoBox.x + isoBox.width / 2;
		const isoCy = isoBox.y + isoBox.height / 2;
		await page.touchscreen.tap(isoCx + 15, isoCy);
		const card = page.getByTestId('map-company-card');
		await expect(card).toBeVisible();
		await expect(card).toContainText('Lumen Devices');
		await assertMinTapTargets(page, 'map company card');

		// 2. Tap in empty space clears selection
		const movedPlotBox = (await plot.boundingBox())!;
		await page.touchscreen.tap(movedPlotBox.x + movedPlotBox.width - 12, movedPlotBox.y + movedPlotBox.height - 12);
		await expect(card).toHaveCount(0);

		// 3. One-finger pan of 40px selects nothing
		await dispatchTouchPan(page, isoCx, isoCy + movedPlotBox.y - plotBox.y, 40, 0);
		await expect(card).toHaveCount(0);
		await expect(page.getByTestId('map-tap-picker')).toHaveCount(0);

		// 4. Tap where 3 dots are within 22px -> shows map-tap-picker with 3 rows
		const c3Box = (await plot.getByTestId(`map-dot-${CLUSTER3_ID}`).boundingBox())!;
		await page.touchscreen.tap(c3Box.x + c3Box.width / 2, c3Box.y + c3Box.height / 2);
		const picker = page.getByTestId('map-tap-picker');
		await expect(picker).toBeVisible();
		await expect(picker.locator('.picker-row')).toHaveCount(3);
		await assertMinTapTargets(page, 'map tap picker');
		await picker.locator('.picker-row').first().tap();
		await expect(picker).toHaveCount(0);
		await expect(card).toBeVisible();

		// 5. Dense cluster (>6 candidates) shows 6 rows + "Zoom in here", pressing raises zoom readout
		await expect.poll(async () => {
			const cardRect = (await card.boundingBox())!;
			const sheetRect = (await page.getByTestId('map-sheet-collapsed').boundingBox())!;
			return cardRect.y + cardRect.height <= sheetRect.y;
		}).toBe(true);
		const d7Box = (await plot.getByTestId(`map-dot-${DENSE7_ID}`).boundingBox())!;
		await page.touchscreen.tap(d7Box.x + d7Box.width / 2, d7Box.y + d7Box.height / 2);
		await expect(picker).toBeVisible();
		await expect(picker.locator('.picker-row')).toHaveCount(6);
		const zoomHereBtn = picker.getByRole('button', { name: /Zoom in here to see all 7/i });
		await expect(zoomHereBtn).toBeVisible();
		const zoomBefore = await page.locator('.zoom-pct').textContent();
		expect(zoomBefore).toBe('100%');
		await zoomHereBtn.tap();
		await expect(picker).toHaveCount(0);
		const zoomAfter = parseInt((await page.locator('.zoom-pct').textContent()) || '0', 10);
		expect(zoomAfter).toBeGreaterThan(100);

		// Spotlight keeps the zoomed cluster identifiable: dashed ring, pill, focused vs dimmed dots
		const clusterRing = plot.getByTestId('map-cluster-ring');
		const clusterPill = page.getByTestId('map-cluster-pill');
		await expect(clusterRing).toBeVisible();
		await expect(clusterPill).toBeVisible();
		await expect(clusterPill).toContainText('7 in this spot');
		await assertMinTapTargets(page, 'map cluster spotlight');
		await expect(plot.getByTestId(`map-dot-${DENSE7_ID}`)).toHaveClass(/\bfocused\b/);
		await expect(plot.locator('.dot.focused')).toHaveCount(7);
		await expect(plot.locator('.edge-dots')).toHaveClass(/\bdimmed\b/);
		// Wait for animated zoom to reach ~250%
		await expect
			.poll(async () => parseInt((await page.locator('.zoom-pct').textContent()) || '0', 10))
			.toBeGreaterThanOrEqual(240);
		// Tapping the pill clears the spotlight
		await clusterPill.tap();
		await expect(clusterPill).toHaveCount(0);
		await expect(clusterRing).toHaveCount(0);

		// Fit back to data, then tap You directly -> opens You scores card with no Mark/company link
		await page.getByRole('button', { name: 'Fit to data' }).tap();
		const youCircle = plot.getByTestId('map-dot-you').locator('circle').first();
		const youBox = (await youCircle.boundingBox())!;
		await page.touchscreen.tap(youBox.x + youBox.width / 2, youBox.y + youBox.height / 2);
		const youCard = page.getByTestId('map-you-card');
		await expect(youCard).toBeVisible();
		await expect(youCard).toContainText('You');
		await expect(youCard).toContainText('Economy +8 · choices -6');
		await expect(youCard.getByRole('link', { name: /Back to your report/i })).toBeVisible();
		await expect(youCard.getByRole('button', { name: /Mark/i })).toHaveCount(0);
		await expect(youCard.getByRole('link', { name: /Open company/i })).toHaveCount(0);

		// 6. Crowded tap including You -> You appears first in picker and opens You card
		await page.goto(`/map?report=${FIXTURE_CROWDED_YOU}`);
		const crowdedYou = page.getByTestId('public-alignment-plot').getByTestId('map-dot-you').locator('circle').first();
		const cyBox = (await crowdedYou.boundingBox())!;
		await page.touchscreen.tap(cyBox.x + cyBox.width / 2, cyBox.y + cyBox.height / 2);
		await expect(picker).toBeVisible();
		await expect(picker.locator('.picker-row').first()).toContainText('You');
		await picker.locator('.picker-row').first().tap();
		await expect(page.getByTestId('map-you-card')).toBeVisible();
	});

	test('Crowded map picker fits above the Companies sheet on a short screen', async ({ page }) => {
		await page.setViewportSize({ width: 360, height: 570 });
		await page.goto('/map');
		const dense = page.getByTestId(`map-dot-${DENSE7_ID}`);
		const dot = (await dense.boundingBox())!;
		await page.touchscreen.tap(dot.x + dot.width / 2, dot.y + dot.height / 2);

		const picker = page.getByTestId('map-tap-picker');
		const sheet = page.getByTestId('map-sheet-collapsed');
		const zoom = picker.getByRole('button', { name: 'Zoom in here to see all 7' });
		await expect(picker).toBeVisible();
		await expect(picker.getByRole('listitem')).toHaveCount(6);

		async function fitsAboveSheet() {
			const panel = await picker.boundingBox();
			const button = await zoom.boundingBox();
			const drawer = await sheet.boundingBox();
			return Boolean(panel && button && drawer &&
				panel.x >= 0 && panel.x + panel.width <= 360 && panel.y >= 0 &&
				panel.y + panel.height <= drawer.y && button.y + button.height <= drawer.y);
		}

		await expect.poll(fitsAboveSheet).toBe(true);
		const options = picker.locator('.picker-list');
		await expect.poll(() => options.evaluate((list) => list.scrollHeight > list.clientHeight)).toBe(true);
		await options.evaluate((list) => (list.scrollTop = list.scrollHeight));
		await expect.poll(() => options.evaluate((list) => list.scrollTop)).toBeGreaterThan(0);

		await page.setViewportSize({ width: 360, height: 540 });
		await expect.poll(fitsAboveSheet).toBe(true);
		await zoom.tap();
		await expect(picker).toHaveCount(0);
	});

	test('Map sheet: collapsed count, Show list expands, tapping row collapses and selects company', async ({
		page
	}) => {
		await page.goto(`/map?report=${FIXTURE_PLACED}`);
		const collapsed = page.getByTestId('map-sheet-collapsed');
		await expect(collapsed).toBeVisible();
		await expect(collapsed).toContainText('12 companies');

		await collapsed.getByRole('button', { name: 'Show list' }).tap();
		const expanded = page.getByTestId('map-sheet-expanded');
		await expect(expanded).toBeVisible();
		await assertMinTapTargets(page, 'expanded map sheet');

		// Tap row (not its name link) for Lumen Devices -> collapses sheet and selects company
		const lumenRow = expanded.locator('li[data-row-id="44444444-4444-4444-8444-444444444444"]');
		await lumenRow.locator('.row-meta').first().tap();
		await expect(expanded).toHaveCount(0);
		await expect(collapsed).toBeVisible();
		const card = page.getByTestId('map-company-card');
		await expect(card).toBeVisible();
		await expect(card).toContainText('Lumen Devices');
	});

	test('Selected company card scrolls clear of the compact Companies bar', async ({ page }) => {
		await page.setViewportSize({ width: 360, height: 570 });
		await page.goto('/map');
		const bar = page.getByTestId('map-sheet-collapsed');
		const dot = (await page.getByTestId(`map-dot-${ISOLATED_ID}`).boundingBox())!;
		await page.touchscreen.tap(dot.x + dot.width / 2, dot.y + dot.height / 2);
		const card = page.getByTestId('map-company-card');
		await expect(card).toBeVisible();
		await expect.poll(async () => {
			const cardRect = await card.boundingBox();
			const barRect = await bar.boundingBox();
			return Boolean(cardRect && barRect && cardRect.y >= 0 &&
				cardRect.y + cardRect.height <= barRect.y && 570 - barRect.y <= 74);
		}).toBe(true);
		await expect(card.getByRole('link', { name: /Open company/ })).toBeInViewport();
		await expect(bar.getByRole('button', { name: 'Show list' })).toBeInViewport();
	});

	test('Map sort closes on a second tap and after choosing an option', async ({ page }) => {
		await page.goto('/map');
		await page.getByRole('button', { name: 'Show list' }).tap();
		const sheet = page.getByRole('dialog', { name: 'Companies' });
		const sort = sheet.getByRole('button', { name: /^Sort by/ });
		const options = sheet.getByRole('listbox', { name: 'Sort by' });

		await sort.tap();
		await expect(options).toBeVisible();
		await sort.tap();
		await expect(sort).toHaveAttribute('aria-expanded', 'false');
		await expect(options).toHaveCount(0);

		await sort.tap();
		await options.getByRole('option', { name: 'A–Z' }).tap();
		await expect(sort).toHaveText('A–Z');
		await expect(sort).toHaveAttribute('aria-expanded', 'false');
		await expect(options).toHaveCount(0);
	});

	test('Map sheet swipe: live drag up/down, list-top pull-to-dismiss, and small-drag snapback', async ({
		page
	}) => {
		await page.goto(`/map?report=${FIXTURE_PLACED}`);
		const collapsed = page.getByTestId('map-sheet-collapsed');
		const expanded = page.getByTestId('map-sheet-expanded');
		await expect(collapsed).toBeVisible();

		// Helper to dispatch a touch drag on an arbitrary selector, optionally returning mid-drag sheet top.
		async function dragSheet(selector: string, dy: number, steps = 6) {
			return page.evaluate(
				({ selector, dy, steps }) => {
					const target = document.querySelector(selector)!;
					const sheet = document.querySelector('.map-sheet')!;
					const r = target.getBoundingClientRect();
					const x0 = r.left + r.width / 2;
					const y0 = r.top + Math.min(24, r.height / 2);
					const startTop = sheet.getBoundingClientRect().top;

					const dispatch = (type: string, clientY: number) => {
						const changedTouches = [{ clientX: x0, clientY }];
						const touches = type === 'touchend' ? [] : changedTouches;
						const event = new Event(type, { bubbles: true, cancelable: true });
						target.dispatchEvent(Object.assign(event, { touches, changedTouches }));
					};

					dispatch('touchstart', y0);
					let midTop = startTop;
					for (let i = 1; i <= steps; i++) {
						dispatch('touchmove', y0 + (dy * i) / steps);
						if (i === Math.floor(steps / 2)) {
							midTop = sheet.getBoundingClientRect().top;
						}
					}
					dispatch('touchend', y0 + dy);
					return { startTop, midTop };
				},
				{ selector, dy, steps }
			);
		}

		// 1. Swipe up on collapsed bar tracks finger live and expands sheet
		const up = await dragSheet('.sheet-drag-header', -220);
		expect(up.midTop).toBeLessThan(up.startTop - 40);
		await expect(expanded).toBeVisible();

		// Wait for slide-up transition to settle
		await page.waitForTimeout(400);

		// 2. Small slow drag down (< threshold, 0 velocity after pause) snaps back open
		await page.evaluate(async () => {
			const target = document.querySelector('.sheet-drag-header')!;
			const r = target.getBoundingClientRect();
			const x0 = r.left + r.width / 2;
			const y0 = r.top + 20;
			const dispatch = (type: string, clientY: number) => {
				const changedTouches = [{ clientX: x0, clientY }];
				const touches = type === 'touchend' ? [] : changedTouches;
				const event = new Event(type, { bubbles: true, cancelable: true });
				target.dispatchEvent(Object.assign(event, { touches, changedTouches }));
			};
			dispatch('touchstart', y0);
			dispatch('touchmove', y0 + 20);
			dispatch('touchmove', y0 + 35);
			await new Promise((res) => setTimeout(res, 130));
			dispatch('touchend', y0 + 35);
		});
		await expect(expanded).toBeVisible();
		await page.waitForTimeout(400);

		// 3. Pull down on the scrollable company list when at scrollTop === 0 dismisses sheet
		const downFromList = await dragSheet('.rows-scroll', 220);
		expect(downFromList.midTop).toBeGreaterThan(downFromList.startTop + 40);
		await expect(collapsed).toBeVisible();
		await expect(expanded).toHaveCount(0);
	});

	test('Your reports mobile sheet: rename Enter/Esc, remove confirmation, identical row heights, empty state', async ({
		page
	}) => {
		await page.goto('/');
		await page.evaluate(() => {
			localStorage.setItem(
				'corpoethics.reports',
				JSON.stringify([
					{
						id: 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa',
						edit_token: 'tok-1',
						created_at: new Date().toISOString(),
						updated_at: new Date().toISOString(),
						mode: 'both',
						length: 'short',
						label: 'Dec 13 · Morningside Coffee'
					}
				])
			);
		});
		await page.reload();

		// Open menu -> open Your reports sheet
		await page.getByRole('button', { name: /Open menu, 1 saved report/i }).tap();
		await page.getByRole('dialog', { name: 'Menu' }).getByRole('button', { name: /Your reports/i }).tap();

		const sheet = page.getByRole('dialog', { name: 'Your reports' });
		await expect(sheet).toBeVisible();
		await assertMinTapTargets(page, 'your reports sheet');

		const row = sheet.locator('li.sheet-item').first();
		const normalH = (await row.boundingBox())!.height;

		// Rename: Enter saves, Esc cancels, height identical
		await row.getByRole('button', { name: /^Rename /i }).tap();
		const renameField = sheet.getByLabel('Rename report');
		await expect(renameField).toBeFocused();
		const renameH = (await row.boundingBox())!.height;
		expect(renameH).toBe(normalH);

		await renameField.fill('Cancelled Name');
		await renameField.press('Escape');
		await expect(sheet.getByRole('link', { name: /Cancelled Name/i })).toHaveCount(0);

		await row.getByRole('button', { name: /^Rename /i }).tap();
		await sheet.getByLabel('Rename report').fill('Groceries List');
		await sheet.getByLabel('Rename report').press('Enter');
		await expect(sheet.getByRole('link', { name: /Groceries List/i })).toBeVisible();

		// Remove confirmation: same height, Keep it focused, Remove deletes last report -> empty message & badge gone
		await row.getByRole('button', { name: /^Remove Groceries List from this device/i }).tap();
		const removeH = (await row.boundingBox())!.height;
		expect(removeH).toBe(normalH);
		await expect(sheet.getByText('Remove from device?')).toBeVisible();
		await expect(sheet.getByText('Its link still works.')).toBeVisible();
		await expect(sheet.getByRole('button', { name: 'Keep it' })).toBeFocused();
		await assertMinTapTargets(page, 'your reports remove row');

		await sheet.getByRole('button', { name: 'Remove' }).tap();
		await expect(sheet.getByText('No reports saved on this device yet.')).toBeVisible();
		await expect(page.getByTestId('mobile-reports-badge')).toHaveCount(0);
	});

	test('No sideways scroll at 360px and 430px widths too', async ({ page }) => {
		for (const width of [360, 430]) {
			await page.setViewportSize({ width, height: 844 });
			for (const url of ['/', '/quiz', '/map', `/map?report=${FIXTURE_PLACED}`]) {
				await page.goto(url);
				await assertNoSidewaysScroll(page, width, url);
			}
		}
	});
});

test('Desktop Your reports popover: row height is identical in normal, renaming, and removing states', async ({
	page
}) => {
	await page.setViewportSize({ width: 1280, height: 900 });
	await page.goto('/');
	await page.evaluate(() => {
		localStorage.setItem(
			'corpoethics.reports',
			JSON.stringify([
				{
					id: 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa',
					edit_token: 'tok-1',
					created_at: new Date().toISOString(),
					updated_at: new Date().toISOString(),
					mode: 'both',
					length: 'short',
					label: 'Dec 13 · Morningside Coffee, Lumen X2'
				}
			])
		);
	});
	await page.reload();

	await page.getByRole('button', { name: /Your reports/i }).click();
	const pop = page.getByRole('dialog', { name: 'Your reports' });
	const row = pop.locator('li.pop-item').first();

	const normalH = (await row.boundingBox())!.height;

	await row.getByRole('button', { name: /^Rename /i }).click();
	await expect(pop.getByLabel('Rename report')).toBeFocused();
	const renameH = (await row.boundingBox())!.height;
	expect(renameH).toBe(normalH);
	await pop.getByLabel('Rename report').press('Escape');

	await row.getByRole('button', { name: /^Remove /i }).click();
	await expect(pop.getByText('Remove from device?')).toBeVisible();
	await expect(pop.getByText('Its link still works.')).toBeVisible();
	await expect(pop.getByRole('button', { name: 'Keep it' })).toBeFocused();
	const removeH = (await row.boundingBox())!.height;
	expect(removeH).toBe(normalH);
});
