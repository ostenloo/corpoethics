import { test, expect } from '@playwright/test';

test.describe('Corpoethics v3 quiz, report, map & redesign', () => {
	test('report balance updates with keyboard and fits a narrow screen', async ({ page, request }) => {
		const created = await request.post('/v1/profiles', {
			data: {
				mode: 'both',
				items: [{
					raw_input: 'Morningside Coffee',
					entity_id: '11111111-1111-4111-8111-111111111111',
					usage: 'daily'
				}]
			}
		});
		await expect(created).toBeOK();
		const { profile, edit_token: editToken } = await created.json();
		await page.goto(`/r/${profile.id}#edit=${editToken}`);
		await expect(page.getByRole('link', { name: 'Edit answers' })).toBeVisible();

		const balance = page.getByRole('radiogroup', { name: 'Balance values and politics' });
		const even = balance.getByRole('radio', { name: 'Even', exact: true });
		const formula = page.getByRole('status').filter({ hasText: 'Fit = values match' });
		const overallFit = page.locator('.overall-num');
		await expect(even).toBeChecked();
		await expect(overallFit).toHaveText('28');

		await even.press('ArrowRight');
		await expect(balance.getByRole('radio', { name: 'Mostly politics' })).toBeChecked();
		await expect(formula).toHaveText('Fit = values match × 25% + political closeness × 75%');
		await expect(overallFit).toHaveText('21');

		await page.setViewportSize({ width: 320, height: 700 });
		const allValues = balance.getByRole('radio', { name: 'All values' });
		await allValues.click();
		await expect(allValues).toBeChecked();
		await expect(formula).toHaveText('Fit = values match × 100% + political closeness × 0%');
		await expect(overallFit).toHaveText('41');
		expect(
			await balance.evaluate((group) => group.scrollWidth - group.clientWidth)
		).toBeLessThanOrEqual(0);
	});

	test('Values-only quiz enforces required answers, preserves on reload, omits uncovered issues', async ({ page }) => {
		await page.goto('/quiz');
		await expect(page.getByRole('heading', { name: /Who’s really behind/i })).toBeVisible();

		// Pick Values mode and Short length (5 questions)
		await page.getByRole('button', { name: /^Values How companies/i }).click();
		await page.getByRole('button', { name: /^Short/i }).click();
		await page.getByRole('button', { name: 'Start the quiz' }).click();

		// Values step: Continue disabled until all 5 answered; no dealbreakers or data badges
		await expect(page.getByRole('heading', { name: /How much does it matter/i })).toBeVisible();
		await expect(page.getByText('Short quiz · 0 of 5 answered')).toBeVisible();
		await expect(page.getByText(/Dealbreaker/i)).toHaveCount(0);
		await expect(page.getByText(/Not enough data/i)).toHaveCount(0);

		const contBtn = page.getByRole('button', { name: 'Continue' });
		await expect(contBtn).toBeDisabled();
		const stepBar = page.locator('ol[aria-label="Quiz steps"]');
		await expect(stepBar.getByRole('button', { name: '2. Your stuff' })).toBeDisabled();
		await expect(stepBar.getByRole('button', { name: '3. Check' })).toBeDisabled();

		// Answer first 3 questions, reload, verify preserved
		const rows = page.locator('fieldset.q-row');
		await expect(rows).toHaveCount(5);
		for (let i = 0; i < 3; i++) {
			await rows.nth(i).getByRole('button', { name: 'A lot' }).click();
		}
		await expect(page.getByText('Short quiz · 3 of 5 answered')).toBeVisible();

		await page.reload();
		await expect(page.getByText('Short quiz · 3 of 5 answered')).toBeVisible();

		// Answer remaining 2
		for (let i = 3; i < 5; i++) {
			await rows.nth(i).getByRole('button', { name: 'Top priority' }).click();
		}
		await expect(contBtn).toBeEnabled();
		await contBtn.click();

		// Values-only skips Politics and goes straight to Your stuff
		await expect(page.getByRole('heading', { name: 'What do you use?' })).toBeVisible();

		// Browse by category reads the category's own tags, not a name search for its
		// label, and a category with nothing tagged to it is not offered at all.
		const catPills = page.locator('.cat-pills');
		await expect(catPills.getByRole('button', { name: 'Coffee' })).toBeVisible();
		await expect(catPills.getByRole('button', { name: 'Retail' })).toHaveCount(0);
		await catPills.getByRole('button', { name: 'Coffee' }).click();
		await expect(page.getByRole('button', { name: /Add Field & Fern Roasters/i })).toBeVisible();

		await page.getByLabel('Add a brand or product').fill('Morningside');
		await page.getByRole('button', { name: /Add Morningside Coffee/i }).click();

		// Navigate via the quiz progress bars: back to Values, then forward to Check
		await stepBar.getByRole('button', { name: '1. Values' }).click();
		await expect(page.getByRole('heading', { name: /How much does it matter/i })).toBeVisible();
		await expect(stepBar.getByRole('button', { name: '4. Report' })).toBeDisabled();
		await stepBar.getByRole('button', { name: '3. Check' }).click();

		await expect(page.getByRole('heading', { name: 'Does this look right?' })).toBeVisible();
		await page.getByRole('button', { name: 'See my report' }).click();

		// Done step
		await expect(page.getByRole('heading', { name: 'Your report is ready' })).toBeVisible();
		await expect(page.getByText('Saved on this device')).toBeVisible();
		await page.getByRole('link', { name: 'Open my report' }).click();

		await expect(page).toHaveURL(/\/r\/[0-9a-f-]+$/);
		await expect(page.getByRole('heading', { name: 'How well your stuff fits you' })).toBeVisible();
		await expect(page.getByText(/Not enough data/i)).toHaveCount(0);
		// No balance control in values-only mode
		await expect(page.getByRole('heading', { name: 'Balance values and politics' })).toHaveCount(0);
	});

	test('Both-mode quiz -> report balance control -> alignment map geometry, filter & hover -> edit & token protection -> delete', async ({ page, browser }) => {
		await page.setViewportSize({ width: 1280, height: 900 });
		await page.goto('/quiz');

		// Both + Short
		await page.getByRole('button', { name: /^Values and politics/i }).click();
		await page.getByRole('button', { name: /^Short/i }).click();
		await page.getByRole('button', { name: 'Start the quiz' }).click();

		// Answer 5 values questions
		const valRows = page.locator('fieldset.q-row');
		await expect(valRows).toHaveCount(5);
		for (let i = 0; i < 5; i++) {
			await valRows.nth(i).getByRole('button', { name: 'A lot' }).click();
		}
		await page.getByRole('button', { name: 'Continue' }).click();

		// Answer 6 politics statements (5 answers + 1 Skip)
		await expect(page.getByRole('heading', { name: 'Where do you stand?' })).toBeVisible();
		const polRows = page.locator('fieldset.q-row');
		await expect(polRows).toHaveCount(6);
		for (let i = 0; i < 5; i++) {
			await polRows.nth(i).getByRole('button', { name: 'Agree', exact: true }).click();
		}
		await polRows.nth(5).getByRole('button', { name: 'Skip' }).click();
		await page.getByRole('button', { name: 'Continue' }).click();

		// Add 2 products
		await page.getByLabel('Add a brand or product').fill('Morningside');
		await page.getByRole('button', { name: /Add Morningside Coffee/i }).click();
		await page.getByLabel('Add a brand or product').fill('Lumen');
		await page.getByRole('button', { name: /Add Lumen X2/i }).click();
		await page.getByRole('button', { name: 'Check my list' }).click();

		await page.getByRole('button', { name: 'See my report' }).click();
		await page.getByRole('link', { name: 'Open my report' }).click();
		await expect(page).toHaveURL(/\/r\/[0-9a-f-]+$/);
		const reportUrl = page.url();

		// Balance control switches overall fit instantly
		await expect(page.getByRole('heading', { name: 'Balance values and politics' })).toBeVisible();
		await page.getByRole('radio', { name: 'All politics' }).click();
		await expect(page.getByText('Fit = values match × 0% + political closeness × 100%')).toBeVisible();

		// The report's own map is now a layer on the public map (spec-v4 D1).
		await page.getByRole('link', { name: 'Your alignment map', exact: true }).click();
		await expect(page).toHaveURL(/\/map\?report=[0-9a-f-]+/);
		await expect(page.getByTestId('map-dot-you')).toBeVisible();

		// Return to report, edit answers (change length to Medium), save
		await page.setViewportSize({ width: 1280, height: 900 });
		await page.getByRole('link', { name: /Back to your report/i }).click();
		await page.getByRole('link', { name: 'Edit answers' }).click();
		await expect(page).toHaveURL(/\/quiz\?edit=/);
		await expect(page.getByRole('heading', { name: 'Does this look right?' })).toBeVisible();

		// Change length to Medium and answer the 3 new values questions
		await page.getByRole('button', { name: 'Change quiz type or length' }).click();
		await page.getByRole('button', { name: /^Medium/i }).click();
		await page.getByRole('button', { name: 'Continue editing' }).click();
		const medRows = page.locator('fieldset.q-row');
		await expect(medRows).toHaveCount(8);
		for (let i = 5; i < 8; i++) {
			await medRows.nth(i).getByRole('button', { name: 'Somewhat' }).click();
		}
		await page.getByRole('button', { name: 'Continue' }).click();
		const medPolRows = page.locator('fieldset.q-row');
		await expect(medPolRows).toHaveCount(8);
		for (let i = 6; i < 8; i++) {
			await medPolRows.nth(i).getByRole('button', { name: 'Neutral' }).click();
		}
		await page.getByRole('button', { name: 'Continue' }).click();
		await page.getByRole('button', { name: 'Check my list' }).click();
		await page.getByRole('button', { name: 'Save changes' }).click();

		await expect(page).toHaveURL(reportUrl);
		await expect(page.getByText('Length: medium quiz.')).toBeVisible();

		// Report appears under Your reports in header, and inline rename works
		const trigger = page.getByRole('button', { name: /Your reports/i });
		await expect(trigger).toContainText('1');
		await trigger.click();
		const pop = page.getByRole('dialog', { name: 'Your reports' });
		await expect(pop.getByText('Saved on this device')).toBeVisible();
		await expect(pop.getByRole('link', { name: 'Take a new quiz' })).toBeVisible();
		await pop.getByRole('button', { name: /^Rename /i }).click();
		const renameBox = pop.getByLabel('Rename report');
		await expect(renameBox).toBeFocused();
		// Escape cancels and keeps the old name
		await renameBox.fill('Throwaway');
		await renameBox.press('Escape');
		await expect(pop.getByRole('link', { name: /Throwaway/i })).toHaveCount(0);
		// An empty name keeps the old one
		await pop.getByRole('button', { name: /^Rename /i }).click();
		await pop.getByLabel('Rename report').fill('   ');
		await pop.getByRole('button', { name: 'Save name' }).click();
		await expect(pop.getByRole('link').first()).not.toHaveText(/^\s*$/);
		// Enter saves
		await pop.getByRole('button', { name: /^Rename /i }).click();
		await pop.getByLabel('Rename report').fill('My Weekly Groceries');
		await pop.getByLabel('Rename report').press('Enter');
		await expect(pop.getByRole('link', { name: /My Weekly Groceries/i })).toBeVisible();
		// Remove asks inline first; "Keep it" leaves the entry alone
		await pop.getByRole('button', { name: /^Remove My Weekly Groceries from this device/i }).click();
		await expect(pop.getByText('Remove from device?')).toBeVisible();
		await expect(pop.getByText('Its link still works.')).toBeVisible();
		await expect(pop.getByRole('button', { name: 'Remove' })).toBeVisible();
		await pop.getByRole('button', { name: 'Keep it' }).click();
		await expect(pop.getByRole('link', { name: /My Weekly Groceries/i })).toBeVisible();
		// Closing with Escape hands focus back to the trigger
		await page.keyboard.press('Escape');
		await expect(pop).toHaveCount(0);
		await expect(trigger).toBeFocused();

		// Company pages omit the compare link even when a report is saved.
		await page.goto('/e/22222222-2222-4222-8222-222222222222');
		await expect(page.getByRole('button', { name: 'Copy link' })).toBeVisible();
		await expect(page.getByRole('link', { name: 'Compare with my values' })).toHaveCount(0);

		// Previously shared company-focused report URLs still open the focused view.
		await page.goto(`${reportUrl}?company=22222222-2222-4222-8222-222222222222&company_name=Halvard+Group&company_slug=halvard-group`);
		await expect(page.getByText(/is behind|lead back to/)).toBeVisible();
		await page.goto(reportUrl);

		// Share link in a fresh browser context (no edit_token) cannot edit or delete
		const guestCtx = await browser.newContext();
		const guestPage = await guestCtx.newPage();
		await guestPage.goto(reportUrl);
		await expect(guestPage.getByRole('heading', { name: 'How well your stuff fits you' })).toBeVisible();
		await expect(guestPage.getByRole('link', { name: 'Edit answers' })).toHaveCount(0);
		await expect(guestPage.getByRole('button', { name: 'Delete my report' })).toHaveCount(0);
		const profileId = reportUrl.split('/').pop()!;
		const patchStatus = await guestPage.evaluate(async (id) => {
			const r = await fetch(`/v1/profiles/${id}`, {
				method: 'PATCH',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ fit_politics_weight: 0 })
			});
			return r.status;
		}, profileId);
		expect(patchStatus).toBe(403);
		await guestCtx.close();

		// Delete report with edit_token -> visiting report returns 404
		await page.getByRole('button', { name: 'Delete my report' }).click();
		await page.getByRole('button', { name: 'Yes, delete' }).click();
		await expect(page).toHaveURL(/\/\?deleted=1$/);
		const afterDel = await page.goto(reportUrl);
		expect(afterDel?.status()).toBe(404);
	});

	test('Home featured chain, Entity explorer omits uncovered issues, About, Sources, and no /admin', async ({ page }) => {
		await page.setViewportSize({ width: 1280, height: 900 });
		await page.goto('/');
		const heroH1 = page.getByRole('heading', { name: /Know who’s behind the brands you buy/i });
		await expect(heroH1).toBeVisible();
		await expect(page.getByText('Who really owns it?')).toBeVisible();
		await expect(page.getByText('Morningside Coffee').first()).toBeVisible();

		// Switching between 2-rung and 4-rung slides must not shift the headline or carousel height
		const h1Before = await heroH1.boundingBox();
		const cardBefore = await page.locator('.hero-carousel').boundingBox();
		await page.getByRole('button', { name: 'Next company' }).click();
		const h1After = await heroH1.boundingBox();
		const cardAfter = await page.locator('.hero-carousel').boundingBox();
		expect(h1After!.y).toBe(h1Before!.y);
		expect(cardAfter!.height).toBe(cardBefore!.height);

		await page.goto('/e/22222222-2222-4222-8222-222222222222');
		await expect(page).toHaveURL(/\/e\/halvard-group$/);
		await expect(page.getByRole('heading', { name: 'Halvard Group', level: 1 })).toBeVisible();
		await expect(page.getByText('Top of its ownership chain')).toBeVisible();
		await expect(page.getByText('in the last 10 years, whole group')).toBeVisible();
		await expect(page.getByText('3 incidents, mostly at Ridgeway Logistics')).toBeVisible();
		// Record by issue: covered issues only; zero-incident covered issues in the dashed line
		const record = page.locator('#record');
		const pollutionCard = record.getByRole('button', { name: /Pollution/ });
		await expect(pollutionCard).toBeVisible();
		await expect(pollutionCard).toContainText('Worse than most');
		await expect(record.locator('.clean-line')).toContainText('No incidents on record: product safety');
		await expect(page.getByText(/Not enough data/i)).toHaveCount(0);
		await expect(record.getByText(/Animal welfare/i)).toHaveCount(0);

		// Incidents: plain titles, similar rows collapse, year headers
		const incidents = page.locator('#incidents');
		await expect(incidents.getByText('3 of 3 loaded')).toBeVisible();
		await expect(incidents.getByText('Cleanup order at a fuel station')).toBeVisible();
		await expect(incidents.getByText('Cleanup order at a rail yard')).toHaveCount(0);
		await incidents.getByRole('button', { name: '+1 similar at Ridgeway Logistics' }).click();
		await expect(incidents.getByText('Cleanup order at a rail yard')).toBeVisible();
		await expect(incidents.getByRole('button', { name: /2026/ })).toHaveAttribute('aria-expanded', 'true');

		// No Collapse button on Incidents; picking an issue filters with a removable chip
		await expect(incidents.getByRole('button', { name: 'Collapse' })).toHaveCount(0);
		await pollutionCard.click();
		await expect(pollutionCard).toHaveAttribute('aria-pressed', 'true');
		await expect(incidents.getByRole('button', { name: 'Remove filter Pollution' })).toBeVisible();
		await pollutionCard.click();
		await expect(pollutionCard).toHaveAttribute('aria-pressed', 'false');

		// The group list links to each subsidiary's own page; it is not a filter
		const ridgewayLink = page.locator('#ownership').getByRole('link', { name: /Ridgeway Logistics/ });
		await expect(ridgewayLink).toHaveAttribute('href', /^\/e\/(ridgeway-logistics|33333333-)/);
		await expect(page.locator('#ownership').getByRole('button')).toHaveCount(0);
		await expect(page.locator('#ownership').getByRole('link', { name: /Halvard Group/ })).toHaveCount(0);

		// Company filter from an incident row's company chip
		await incidents.getByRole('button', { name: 'Ridgeway Logistics', exact: true }).first().click();
		await expect(incidents.getByText('2 of 2 loaded · filtered')).toBeVisible();
		await expect(incidents.getByRole('button', { name: 'Remove filter Ridgeway Logistics' })).toBeVisible();
		await expect(page).toHaveURL(/company=33333333/);

		// Biggest penalty drops the year headers
		await incidents.getByRole('radio', { name: 'Biggest penalty' }).click();
		await expect(incidents.getByText('Largest penalties first')).toBeVisible();

		// Small screens: no horizontal overflow at 390px
		await page.setViewportSize({ width: 390, height: 844 });
		const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
		expect(overflow).toBeLessThanOrEqual(0);
		await page.setViewportSize({ width: 1280, height: 900 });

		await page.goto('/about');
		await expect(page.getByText('We only score what we can show.')).toBeVisible();

		await page.goto('/sources');
		await expect(page.getByText('EPA ECHO')).toBeVisible();

		const adminRes = await page.goto('/admin');
		expect(adminRes?.status()).toBe(404);
	});

	test('company page renders repeated public-data records from the same year', async ({ page }) => {
		const pageErrors: string[] = [];
		page.on('pageerror', (error) => pageErrors.push(error.message));
		await page.goto('/e/halvard-group');

		const publicData = page.getByRole('heading', { name: 'Other public data' }).locator('..');
		await expect(publicData.getByText('tri total releases lbs, 2025', { exact: true })).toHaveCount(2);
		await expect(publicData.getByText(/labor rating, 2025$/)).toHaveCount(2);
		const incidents = page.locator('#incidents');
		await expect(incidents.getByText('3 of 3 loaded')).toBeVisible();
		await incidents.getByRole('radio', { name: 'Biggest penalty' }).click();
		await expect(incidents.getByText('Largest penalties first')).toBeVisible();
		expect(pageErrors).toEqual([]);
	});

	test('similar incidents load only on scroll or an explicit request', async ({ page }) => {
		await page.goto('/e/halvard-group');
		const offsets: number[] = [];
		await page.route('**/incidents?*', async (route) => {
			const params = new URL(route.request().url()).searchParams;
			const offset = Number(params.get('cursor') ?? 0);
			offsets.push(offset);
			const response = await route.fetch();
			const data = await response.json();
			const sample = data.incidents[0];
			const incidents = Array.from({ length: Math.min(20, 61 - offset) }, (_, i) => {
				const id = String(offset + i + 1);
				return { ...sample, id, group_key: offset < 40 ? sample.group_key : id };
			});
			await route.fulfill({
				json: {
					...data,
					incidents,
					total: 61,
					total_all: 61,
					year_counts: [{ year: 2026, count: 61 }],
					next_cursor: offset + 20 < 61 ? String(offset + 20) : null
				}
			});
		});

		const section = page.locator('#incidents');
		await section.getByRole('radio', { name: 'All years' }).click();
		const box = section.getByRole('region', { name: 'Incident list, scrolls' });
		const more = section.getByRole('button', { name: 'Load more incidents' });
		await expect(section.getByText('20 of 61 loaded')).toBeVisible();
		await expect(box.locator('.inc-row')).toHaveCount(20);
		await expect(more).toHaveCount(0);
		await box.evaluate((el) => el.scrollTop = el.scrollHeight);
		await expect(section.getByText('40 of 61 loaded')).toBeVisible();
		await box.getByRole('button', { name: 'Hide similar' }).click();
		await expect(box.getByRole('button', { name: '+39 similar at Ridgeway Logistics' })).toBeVisible();
		await expect(more).toBeVisible();
		expect(offsets).toEqual([0, 20]);
		await more.click();
		await expect(section.getByText('60 of 61 loaded')).toBeVisible();
		await expect(more).toHaveCount(0);
		await box.evaluate((el) => el.scrollTop = el.scrollHeight);
		await expect(section.getByText('61 of 61 loaded')).toBeVisible();
		expect(offsets).toEqual([0, 20, 40, 60]);
		await expect(more).toHaveCount(0);
	});

	test('company page links to the public alignment map, not the reader\'s own report', async ({
		page
	}) => {
		// The link used to point at /r/<your saved report>/map, which only contains the
		// handful of items in that report - and showed nothing at all to a reader who had
		// never taken the quiz.
		await page.goto('/e/halvard-group');
		const mapLink = page.getByRole('link', { name: /See where it sits on the alignment map/i });
		await expect(mapLink).toBeVisible();
		await expect(mapLink).toHaveAttribute('href', '/map?company=halvard-group');

		// A brand has no PAC of its own: the giving shown on its page is its parent's,
		// so the link and the map must both land on the parent rather than claiming the
		// brand has no PAC giving on record.
		await page.goto('/e/morningside-coffee');
		const brandLink = page.getByRole('link', {
			name: /See where Halvard Group sits on the alignment map/i
		});
		await expect(brandLink).toHaveAttribute('href', '/map?company=halvard-group');

		await page.goto('/map?company=morningside-coffee');
		const via = page.getByTestId('map-highlight');
		await expect(via).toContainText('Morningside Coffee is owned by Halvard Group');
		await expect(page.getByTestId('public-alignment-plot').locator('.pin-ring')).toHaveCount(1);
		await expect(page.getByTestId('map-highlight-missing')).toHaveCount(0);

		// Back to the company page to follow its own link.
		await page.goto('/e/halvard-group');
		await mapLink.click();
		await expect(page).toHaveURL(/\/map\?company=halvard-group$/);
		await expect(page.getByText(/Alignment map \u00b7 \d+ companies/)).toBeVisible();

		// Every placed company is drawn, not just the one we arrived with.
		const plot = page.getByTestId('public-alignment-plot');
		await expect(plot.getByTestId('map-dot-22222222-2222-4222-8222-222222222222')).toBeVisible();
		await expect(plot.getByTestId('map-dot-44444444-4444-4444-8444-444444444444')).toBeVisible();
		await expect(page.getByTestId('map-highlight')).toContainText('Halvard Group');
		// The arrived-with company stays marked without hovering, so it is findable
		// among hundreds of otherwise identical dots.
		await expect(plot.locator('.pin-ring')).toHaveCount(1);
		await expect(plot.locator('.pin-mono')).toHaveText('HG');

		// Zoomed-to-data by default: the fit button reads as pressed, and the ticks
		// show the window it settled on.
		const fitBtn = page.getByRole('button', { name: 'Fit to data' });
		await expect(fitBtn).toHaveAttribute('aria-pressed', 'true');

		// + and − step the window; fit returns to the data-fitted bounds.
		await page.getByRole('button', { name: 'Zoom in' }).click();
		await expect(fitBtn).toHaveAttribute('aria-pressed', 'false');

		// Zoomed in, the plot can be dragged. The tick labels move because the axis
		// window moved, which is the observable effect of panning.
		const plotBox = page.getByTestId('public-alignment-plot');
		await expect(plotBox).toHaveClass(/pannable/);
		const ticksBefore = await page.locator('.x-ticks span').first().textContent();
		// The plot sits below the fold at this viewport; without scrolling it into
		// view the synthetic mouse moves land outside the window entirely.
		await plotBox.scrollIntoViewIfNeeded();
		const box = await plotBox.boundingBox();
		await page.mouse.move(box!.x + box!.width / 2, box!.y + box!.height / 2);
		await page.mouse.down();
		await page.mouse.move(box!.x + box!.width / 2 - 120, box!.y + box!.height / 2, { steps: 8 });
		await page.mouse.up();
		await expect
			.poll(async () => page.locator('.x-ticks span').first().textContent())
			.not.toBe(ticksBefore);

		// Fit resets the pan as well as the zoom, while remaining pannable at 100%.
		await fitBtn.click();
		await expect(fitBtn).toHaveAttribute('aria-pressed', 'true');
		await expect(plotBox).toHaveClass(/pannable/);
		const fitX0 = await plotBox.getAttribute('data-x0');
		// Wheel scrolling pans the plot at 100% on desktop; Fit recentres it.
		await plotBox.evaluate((el) => {
			el.dispatchEvent(
				new WheelEvent('wheel', { deltaX: 120, deltaY: 0, bubbles: true, cancelable: true })
			);
		});
		await expect.poll(async () => plotBox.getAttribute('data-x0')).not.toBe(fitX0);
		await expect(fitBtn).toHaveAttribute('aria-pressed', 'false');
		await fitBtn.click();
		await expect(fitBtn).toHaveAttribute('aria-pressed', 'true');
		await expect(plotBox).toHaveAttribute('data-x0', fitX0!);
		await page.getByRole('button', { name: 'Zoom out' }).click();
		await page.getByRole('button', { name: 'Zoom out' }).click();
		await expect(fitBtn).toHaveAttribute('aria-pressed', 'false');
		await expect.poll(async () => plotBox.getAttribute('data-x0')).not.toBe(fitX0);
		await fitBtn.click();
		await expect(fitBtn).toHaveAttribute('aria-pressed', 'true');
		await expect(plotBox).toHaveAttribute('data-x0', fitX0!);

		// Every company is reachable in the sidebar list, which is the a11y route.
		const list = page.getByTestId('map-company-list');
		await expect(list.getByRole('heading', { name: 'Companies' })).toBeVisible();
		await expect(list.getByRole('link', { name: 'Halvard Group' })).toHaveAttribute(
			'href',
			'/e/halvard-group'
		);
		await expect(list.getByRole('button', { name: 'Mark Halvard Group on the map' })).toBeVisible();

		// Reachable from anywhere via the navbar.
		await page.goto('/');
		const navMap = page.getByRole('navigation', { name: 'Primary' })
			.getByRole('link', { name: /Alignment map/i });
		await expect(navMap).toBeVisible();
		await navMap.click();
		await expect(page).toHaveURL(/\/map$/);
		await expect(page.getByText(/Alignment map \u00b7 \d+ companies/)).toBeVisible();

		// Reachable directly, with no saved report and no company parameter.
		await page.goto('/map');
		await expect(page.getByText(/Alignment map \u00b7 \d+ companies/)).toBeVisible();
		await expect(plot.getByTestId('map-dot-44444444-4444-4444-8444-444444444444')).toBeVisible();
	});

	test('home page Your reports switches to a swipeable rail past 3 reports', async ({ page }) => {
		const makeReports = (n: number) =>
			Array.from({ length: n }, (_, i) => ({
				id: `00000000-0000-4000-8000-00000000000${i + 1}`,
				edit_token: `tok-${i + 1}`,
				created_at: '2026-12-09T12:00:00Z',
				updated_at: '2026-12-09T12:00:00Z',
				mode: i % 2 === 0 ? 'both' : 'values',
				length: 'short',
				label: `Report #${i + 1} · Sample Brand`
			}));

		await page.goto('/');
		await page.evaluate((items) => {
			localStorage.setItem('corpoethics.reports', JSON.stringify(items));
		}, makeReports(3));
		await page.reload();

		const sec = page.locator('section[aria-labelledby="saved-reports-heading"]');
		await expect(sec).toBeVisible();
		await expect(sec.locator('.saved-grid .saved-card')).toHaveCount(3);
		await expect(sec.locator('.saved-rail')).toHaveCount(0);
		await expect(sec.getByRole('button', { name: 'Next saved reports' })).toHaveCount(0);

		await page.evaluate((items) => {
			localStorage.setItem('corpoethics.reports', JSON.stringify(items));
		}, makeReports(5));
		await page.reload();

		await expect(sec.getByText('5 saved on this device')).toBeVisible();
		await expect(sec.locator('.saved-rail .saved-card')).toHaveCount(5);

		const prevBtn = sec.getByRole('button', { name: 'Previous saved reports' });
		const nextBtn = sec.getByRole('button', { name: 'Next saved reports' });
		await expect(prevBtn).toBeDisabled();
		await expect(nextBtn).toBeEnabled();

		await nextBtn.click();
		await expect
			.poll(() => sec.locator('.saved-rail').evaluate((el) => el.scrollLeft))
			.toBeGreaterThan(100);
		await expect(prevBtn).toBeEnabled();

		await prevBtn.click();
		await expect
			.poll(() => sec.locator('.saved-rail').evaluate((el) => el.scrollLeft))
			.toBeLessThan(10);
		await expect(prevBtn).toBeDisabled();

		// No page-level horizontal overflow on mobile
		await page.setViewportSize({ width: 390, height: 844 });
		const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
		expect(overflow).toBeLessThanOrEqual(0);
	});
	test('report is a layer on the public map, not a page of its own', async ({ page }) => {
		const PLACED = 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa';
		const EMPTY = 'bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb';

		// /r/<id>/map is gone; it redirects into the merged map.
		const res = await page.goto(`/r/${PLACED}/map`);
		expect(res?.status()).toBe(200);
		await expect(page).toHaveURL(new RegExp(`/map\\?report=${PLACED}$`));

		// The reader is on the map, and the banner links back to their report.
		await expect(page.getByTestId('map-dot-you')).toBeVisible();
		await expect(page.getByRole('link', { name: '← Back to your report' })).toHaveAttribute(
			'href',
			`/r/${PLACED}`
		);
		// Revised: the link sits unboxed on the eyebrow row, and it is the only one.
		await expect(page.getByRole('link', { name: 'View without your report' })).toHaveCount(0);

		// Sharing a ?report= URL shares a political position, so it must never be
		// publicly cacheable. It may be cached by the one browser that asked for it --
		// recomputing the report on every reload is what made this page slow -- so the
		// invariant is `private`, never `public`.
		const headers = res?.headers() ?? {};
		expect(headers['cache-control']).toContain('private');
		expect(headers['cache-control']).not.toContain('public');

		// Zero of the reader's companies placed is the common case: the page still
		// renders, with the one link back to the report, and sorts the list by closeness.
		await page.goto(`/map?report=${EMPTY}`);
		await expect(page.getByTestId('map-dot-you')).toBeVisible();
		await expect(page.getByTestId('map-report')).toBeVisible();
		await expect(page.getByTestId('map-company-list').getByRole('button', { name: /Sort by/ })).toHaveText('Closest to you');
		await expect(page.getByTestId('map-company-list').locator('.dist-pill').first()).toBeVisible();

		// A bad report id is a bad link, not a broken map.
		await page.goto('/map?report=not-a-uuid');
		await expect(page.getByTestId('map-report-missing')).toBeVisible();
		await expect(page.getByTestId('public-alignment-plot')).toBeVisible();

		// report and company combine.
		await page.goto(`/map?report=${PLACED}&company=halvard-group`);
		await expect(page.getByTestId('map-dot-you')).toBeVisible();
		await expect(page.locator('.pin-ring')).toHaveCount(1);
	});

	test('marks persist per report and only when explicitly set', async ({ page }) => {
		const PLACED = 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa';
		const EMPTY = 'bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb';
		const key = `corpoethics.map.marked.v1:${PLACED}`;

		await page.goto(`/map?report=${PLACED}`);
		const mark = page
			.getByTestId('map-company-list')
			.getByRole('button', { name: /^Mark / })
			.first();
		await expect(mark).toHaveAttribute('aria-pressed', 'false');
		await mark.click();
		await expect(mark).toHaveAttribute('aria-pressed', 'true');

		// Only what was clicked is stored.
		const stored = await page.evaluate((k) => JSON.parse(localStorage.getItem(k) || '[]'), key);
		expect(stored).toHaveLength(1);

		// The plot selects too: clicking a field dot fills it in and stores it, so the
		// dot and the sidebar's button drive one piece of state.
		const field = page
			.getByTestId('public-alignment-plot')
			.getByTestId('map-dot-44444444-4444-4444-8444-444444444444');
		await expect(field).not.toHaveClass(/marked/);
		await field.click();
		await expect(field).toHaveClass(/marked/);
		expect(
			await page.evaluate((k) => JSON.parse(localStorage.getItem(k) || '[]'), key)
		).toHaveLength(2);
		await field.click();
		await expect(field).not.toHaveClass(/marked/);

		await page.reload();
		await expect(
			page.getByTestId('map-company-list').getByRole('button', { name: /^Mark / }).first()
		).toHaveAttribute('aria-pressed', 'true');

		// A different report does not inherit the marks.
		await page.goto(`/map?report=${EMPTY}`);
		await expect(
			page.getByTestId('map-company-list').getByRole('button', { name: /^Mark / }).first()
		).toHaveAttribute('aria-pressed', 'false');
	});

	test('keyboard drives the plot, and ctrl+wheel zooms without scrolling the page', async ({
		page
	}) => {
		await page.goto('/map');
		const plot = page.getByTestId('public-alignment-plot');
		await plot.scrollIntoViewIfNeeded();

		await plot.focus();
		await page.keyboard.press('+');
		await expect(page.getByRole('button', { name: 'Fit to data' })).toHaveAttribute(
			'aria-pressed',
			'false'
		);

		// Round ticks mean the label can repeat after a pan, so assert the window.
		const x0 = await plot.getAttribute('data-x0');
		await page.keyboard.press('ArrowRight');
		await expect.poll(async () => plot.getAttribute('data-x0')).not.toBe(x0);

		await page.keyboard.press('0');
		await expect(page.getByRole('button', { name: 'Fit to data' })).toHaveAttribute(
			'aria-pressed',
			'true'
		);

		// Ctrl+wheel zooms about the cursor and must not scroll the page under it.
		const before = await page.evaluate(() => window.scrollY);
		const box = await plot.boundingBox();
		await page.mouse.move(box!.x + box!.width / 2, box!.y + box!.height / 2);
		// page.mouse.wheel cannot send ctrlKey, so dispatch the event the browser would.
		await page.evaluate(() => {
			const el = document.querySelector('[data-testid="public-alignment-plot"]')!;
			el.dispatchEvent(
				new WheelEvent('wheel', { deltaY: -200, ctrlKey: true, bubbles: true, cancelable: true })
			);
		});
		await expect(page.getByRole('button', { name: 'Fit to data' })).toHaveAttribute(
			'aria-pressed',
			'false'
		);
		expect(await page.evaluate(() => window.scrollY)).toBe(before);
	});

	test('no horizontal scroll at 390px, with and without a report', async ({ page }) => {
		await page.setViewportSize({ width: 390, height: 844 });
		for (const url of ['/map', '/map?report=aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa']) {
			await page.goto(url);
			const overflow = await page.evaluate(
				() => document.documentElement.scrollWidth - document.documentElement.clientWidth
			);
			expect(overflow, url).toBeLessThanOrEqual(1);
		}
	});
});
