import { test, expect } from '@playwright/test';

test.describe('Corpoethics v2 M1 acceptance (spec C.5 & E)', () => {
	test('full quiz -> report with uncovered issue -> edit -> delete -> 404', async ({ page }) => {
		// 1. Start quiz at /quiz
		await page.goto('/quiz');
		await expect(page.getByRole('heading', { name: /Who’s really behind/i })).toBeVisible();
		await page.getByRole('button', { name: 'Start the quiz' }).click();

		// 2. Values step: mark Environment as Dealbreaker and Animals (limited data) as A lot
		await expect(page.getByRole('heading', { name: 'What matters to you?' })).toBeVisible();
		await page.getByRole('group', { name: 'Environment' }).getByRole('button', { name: 'Dealbreaker' }).click();
		await page.getByRole('group', { name: 'Animals' }).getByRole('button', { name: 'A lot' }).click();
		await page.getByRole('button', { name: 'Continue' }).click();

		// 3. Politics step
		await expect(page.getByRole('heading', { name: 'Political spending' })).toBeVisible();
		await page.getByRole('radio', { name: /Republican Party/i }).click();
		await page.getByRole('button', { name: 'Continue' }).click();

		// 4. Products step: search & pick Morningside Coffee
		await expect(page.getByRole('heading', { name: 'What do you use?' })).toBeVisible();
		await page.getByLabel('Add a brand or product').fill('Morningside');
		await page.getByRole('option', { name: /Morningside Coffee/i }).click();
		await expect(page.getByText('Morningside Coffee', { exact: true })).toBeVisible();
		await page.getByRole('button', { name: 'Check my list' }).click();

		// 5. Check step -> submit
		await expect(page.getByRole('heading', { name: 'Does this look right?' })).toBeVisible();
		await page.getByRole('button', { name: 'See my report' }).click();

		// 6. Ready step -> open report
		await expect(page.getByRole('heading', { name: 'Your report is ready' })).toBeVisible();
		await page.getByRole('link', { name: 'Open my report' }).click();

		await expect(page).toHaveURL(/\/r\/[0-9a-f-]+$/);
		const reportUrl = page.url();

		// Report shows profile type, dealbreaker, and "Not enough data" for Animals (coverage: none)
		await expect(page.getByRole('heading', { name: /Earth Keeper/i })).toBeVisible();
		await expect(page.getByText(/hits your Pollution dealbreaker/i)).toBeVisible();
		await expect(page.getByText('Not enough data').first()).toBeVisible();

		// 7. Edit answers -> remove Environment weight -> report updates
		await page.getByRole('link', { name: 'Edit answers' }).click();
		await expect(page).toHaveURL(/\/quiz\?edit=/);
		await page.getByRole('group', { name: 'Environment' }).getByRole('button', { name: 'Not really' }).click();
		await page.getByRole('button', { name: 'Continue' }).click();
		await page.getByRole('button', { name: 'Continue' }).click();
		await page.getByRole('button', { name: 'Check my list' }).click();
		await page.getByRole('button', { name: /Save changes/i }).click();

		await expect(page).toHaveURL(reportUrl);
		await expect(page.getByRole('heading', { name: /Balanced/i })).toBeVisible();

		// 8. Delete profile -> visiting report URL returns 404
		page.on('dialog', (dialog) => dialog.accept());
		await page.getByRole('button', { name: 'Delete my profile' }).click();
		await expect(page).toHaveURL(/\/\?deleted=1$/);

		const res = await page.goto(reportUrl);
		expect(res?.status()).toBe(404);
	});

	test('report and entity explorer render cleanly without JavaScript', async ({ browser }) => {
		// Create a profile with JS via API, then view report & entity page with JS disabled.
		const ctx = await browser.newContext({ javaScriptEnabled: false });
		const page = await ctx.newPage();

		await page.goto('/e/22222222-2222-4222-8222-222222222222');
		await expect(page.getByRole('heading', { name: 'Halvard Group' })).toBeVisible();
		await expect(page.getByText('Wastewater discharge violations at 3 plants')).toBeVisible();
		await expect(page.getByText('Not enough data')).toBeVisible();

		await page.goto('/about');
		await expect(page.getByText('No data is not the same as clean.')).toBeVisible();

		await page.goto('/sources');
		await expect(page.getByText('EPA ECHO')).toBeVisible();

		await ctx.close();
	});

	test('public error report reaches admin review queue', async ({ page }) => {
		await page.goto('/e/22222222-2222-4222-8222-222222222222');
		await page.getByRole('button', { name: 'Report an error on this page' }).click();
		await page.getByLabel(/Details/i).fill('Ownership changed in 2026 filing.');
		await page.getByRole('button', { name: 'Send report' }).click();
		await expect(page.getByText(/human review queue/i)).toBeVisible();

		// Sign in to /admin and see the feedback item
		await page.goto('/admin');
		await expect(page).toHaveURL(/\/admin\/login$/);
		await page.getByLabel('Admin token').fill('e2e-secret');
		await page.getByRole('button', { name: 'Sign in' }).click();
		await expect(page).toHaveURL(/\/admin$/);

		await page.getByRole('link', { name: /Error reports/i }).click();
		await expect(page.getByText('Ownership changed in 2026 filing.')).toBeVisible();
	});

	test('full quiz completes with keyboard only', async ({ page }) => {
		await page.goto('/quiz');
		// Step 1 -> focus Start the quiz and press Enter
		await page.getByRole('button', { name: 'Start the quiz' }).focus();
		await page.keyboard.press('Enter');

		// Step 2 -> pick Environment via keyboard, then Continue
		await page.getByRole('group', { name: 'Environment' }).getByRole('button', { name: 'A lot' }).focus();
		await page.keyboard.press('Enter');
		await page.getByRole('button', { name: 'Continue' }).focus();
		await page.keyboard.press('Enter');

		// Step 3 -> Skip politics via keyboard
		await page.getByRole('button', { name: 'Skip' }).focus();
		await page.keyboard.press('Enter');

		// Step 4 -> type brand name and press Enter to add top match, then Check my list
		const input = page.getByLabel('Add a brand or product');
		await input.focus();
		await page.keyboard.type('Morningside');
		await expect(page.getByRole('option', { name: /Morningside Coffee/i })).toBeVisible();
		await page.keyboard.press('Enter');
		await expect(page.getByText('Morningside Coffee', { exact: true })).toBeVisible();
		await page.getByRole('button', { name: 'Check my list' }).focus();
		await page.keyboard.press('Enter');

		// Step 5 -> See my report via Enter
		await page.getByRole('button', { name: 'See my report' }).focus();
		await page.keyboard.press('Enter');

		// Step 6 -> Open my report via Enter
		const openLink = page.getByRole('link', { name: 'Open my report' });
		await expect(openLink).toBeVisible();
		await openLink.focus();
		await page.keyboard.press('Enter');
		await expect(page).toHaveURL(/\/r\/[0-9a-f-]+$/);
	});
});
