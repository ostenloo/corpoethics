import { test, expect } from '@playwright/test';

test.describe('Corpoethics v3 quiz, report, map & redesign', () => {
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
		await page.getByLabel('Add a brand or product').fill('Morningside');
		await page.getByRole('button', { name: /Add Morningside Coffee/i }).click();
		await page.getByRole('button', { name: 'Check my list' }).click();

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

		// Open Alignment map
		await page.getByRole('link', { name: 'Alignment map', exact: true }).click();
		await expect(page).toHaveURL(/\/r\/[0-9a-f-]+\/map$/);

		// Square plot check at 1280px
		const plotBox = await page.getByTestId('alignment-plot').boundingBox();
		expect(plotBox).not.toBeNull();
		expect(Math.abs(plotBox!.width - plotBox!.height)).toBeLessThanOrEqual(2);

		// List panel height matches chart card height at 1280px
		const chartColBox = await page.locator('.chart-col').boundingBox();
		const listColBox = await page.getByTestId('alignment-list-panel').boundingBox();
		expect(chartColBox).not.toBeNull();
		expect(listColBox).not.toBeNull();
		expect(Math.abs(chartColBox!.height - listColBox!.height)).toBeLessThanOrEqual(4);

		// Hover owner dot -> tooltip and dashed link line appear
		const halvardDot = page.getByTestId('map-dot-22222222-2222-4222-8222-222222222222');
		await halvardDot.hover();
		await expect(page.getByTestId('map-tooltip')).toBeVisible();
		await expect(page.getByTestId('map-link-line')).toHaveCount(1);

		// Filter dropdown updates marks & ranked list immediately
		await page.getByRole('button', { name: /Products:/i }).click();
		await page.getByRole('menuitemcheckbox', { name: 'Lumen X2' }).click();
		await expect(page.getByTestId('map-dot-55555555-5555-4555-8555-555555555555')).toHaveCount(0);
		await expect(page.getByRole('button', { name: /Products: Morningside Coffee/i })).toBeVisible();

		// Check square plot at mobile 390px too
		await page.setViewportSize({ width: 390, height: 844 });
		const mobilePlotBox = await page.getByTestId('alignment-plot').boundingBox();
		expect(mobilePlotBox).not.toBeNull();
		expect(Math.abs(mobilePlotBox!.width - mobilePlotBox!.height)).toBeLessThanOrEqual(2);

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
		await page.getByRole('button', { name: /Your reports/i }).click();
		await page.getByRole('button', { name: /^Rename /i }).click();
		const renameBox = page.getByLabel('Report label');
		await expect(renameBox).toBeVisible();
		await renameBox.fill('My Weekly Groceries');
		await page.getByRole('button', { name: 'Save', exact: true }).click();
		await expect(page.getByRole('link', { name: /My Weekly Groceries/i })).toBeVisible();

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
		await expect(page.getByRole('heading', { name: 'Halvard Group' })).toBeVisible();
		await expect(page.getByRole('complementary').getByText('Pollution')).toBeVisible();
		await expect(page.getByText(/Not enough data/i)).toHaveCount(0);
		await expect(page.getByRole('complementary').getByText('Animal welfare')).toHaveCount(0);

		await page.goto('/about');
		await expect(page.getByText('We only score what we can show.')).toBeVisible();

		await page.goto('/sources');
		await expect(page.getByText('EPA ECHO')).toBeVisible();

		const adminRes = await page.goto('/admin');
		expect(adminRes?.status()).toBe(404);
	});
});
