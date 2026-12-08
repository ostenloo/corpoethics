import { fail, redirect } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import { ADMIN_COOKIE, expectedCookieValue, verifyRawToken } from '$lib/server/auth';

export const load: PageServerLoad = async ({ locals }) => {
	if (locals.isAdmin) {
		throw redirect(303, '/admin');
	}
	return {};
};

export const actions: Actions = {
	login: async ({ request, cookies, url }) => {
		const fd = await request.formData();
		const token = String(fd.get('token') ?? '').trim();
		if (!verifyRawToken(token)) {
			return fail(401, { error: 'Invalid admin token.' });
		}
		cookies.set(ADMIN_COOKIE, expectedCookieValue(), {
			path: '/admin',
			httpOnly: true,
			sameSite: 'strict',
			secure: url.protocol === 'https:',
			maxAge: 60 * 60 * 24 * 7
		});
		throw redirect(303, '/admin');
	}
};
