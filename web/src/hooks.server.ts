import type { Handle } from '@sveltejs/kit';
import { redirect } from '@sveltejs/kit';
import { ADMIN_COOKIE, verifyAdminCookie } from '$lib/server/auth';

export const handle: Handle = async ({ event, resolve }) => {
	const cookieVal = event.cookies.get(ADMIN_COOKIE);
	event.locals.isAdmin = verifyAdminCookie(cookieVal);

	const path = event.url.pathname;
	if (path.startsWith('/admin') && path !== '/admin/login' && !event.locals.isAdmin) {
		throw redirect(303, '/admin/login');
	}

	return resolve(event);
};
