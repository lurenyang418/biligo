import { tick } from 'svelte';
import { readable, writable } from 'svelte/store';

export const browser = typeof window !== 'undefined';

export type Pathname = string;
export type ResolvedPathname = string;

export type RouteId =
	| 'home'
	| 'add-source'
	| 'logs'
	| 'queue'
	| 'settings'
	| 'video-sources'
	| 'videos'
	| 'video-detail';

export interface PageState {
	url: URL;
	params: Record<string, string>;
	routeId: RouteId | null;
}

const STATIC_ROUTES: Record<string, RouteId> = {
	'/': 'home',
	'/add-source': 'add-source',
	'/logs': 'logs',
	'/queue': 'queue',
	'/settings': 'settings',
	'/video-sources': 'video-sources',
	'/videos': 'videos'
};

function normalizePathname(pathname: string): string {
	if (!pathname || pathname === '/') return '/';
	const collapsed = pathname.replace(/\/+$/, '');
	return collapsed || '/';
}

export function matchRoute(pathname: string): {
	routeId: RouteId | null;
	params: Record<string, string>;
} {
	const normalized = normalizePathname(pathname);
	const staticRoute = STATIC_ROUTES[normalized];
	if (staticRoute) {
		return { routeId: staticRoute, params: {} };
	}

	const videoMatch = normalized.match(/^\/video\/([^/]+)$/);
	if (videoMatch) {
		let id = videoMatch[1];
		try {
			id = decodeURIComponent(id);
		} catch {
			// 保留原始路径段，交由页面处理非法 ID。
		}
		return { routeId: 'video-detail', params: { id } };
	}

	return { routeId: null, params: {} };
}

function buildPageState(href: string): PageState {
	const origin = browser ? window.location.origin : 'http://localhost';
	const url = new URL(href, origin);
	const { routeId, params } = matchRoute(url.pathname);
	return { url, params, routeId };
}

function currentHref(): string {
	return browser ? window.location.href : 'http://localhost/';
}

const pageStore = writable<PageState>(buildPageState(currentHref()));

function syncFromLocation() {
	if (!browser) return;
	pageStore.set(buildPageState(window.location.href));
}

if (browser) {
	window.addEventListener('popstate', syncFromLocation);
}

export const page = readable<PageState>(buildPageState(currentHref()), (set) => {
	return pageStore.subscribe(set);
});

export function resolve(path: string): ResolvedPathname {
	if (!path) return '/';
	if (/^[a-zA-Z][a-zA-Z\d+\-.]*:/.test(path) || path.startsWith('//')) {
		return path;
	}
	return path.startsWith('/') ? path : `/${path}`;
}

export async function goto(target: string, options?: { replaceState?: boolean }): Promise<void> {
	if (!browser) return;

	const url = new URL(resolve(target), window.location.origin);
	if (url.origin !== window.location.origin) {
		window.location.assign(url.href);
		return;
	}

	const nextHref = `${url.pathname}${url.search}${url.hash}`;
	const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;
	if (nextHref !== current) {
		if (options?.replaceState) {
			window.history.replaceState(window.history.state, '', nextHref);
		} else {
			window.history.pushState(null, '', nextHref);
		}
	}

	pageStore.set(buildPageState(url.href));
	await tick();
}

export function installLinkInterceptor(doc: Document = document): () => void {
	if (!browser) return () => {};

	const handleClick = (event: MouseEvent) => {
		if (
			event.defaultPrevented ||
			event.button !== 0 ||
			event.metaKey ||
			event.ctrlKey ||
			event.shiftKey ||
			event.altKey
		) {
			return;
		}

		const target = event.target;
		if (!(target instanceof Element)) return;
		const anchor = target.closest('a[href]');
		if (!(anchor instanceof HTMLAnchorElement)) return;
		if (
			anchor.hasAttribute('download') ||
			anchor.hasAttribute('data-reload') ||
			(anchor.target && anchor.target !== '_self') ||
			anchor.rel.split(/\s+/).includes('external')
		) {
			return;
		}

		const hrefAttr = anchor.getAttribute('href');
		if (!hrefAttr || hrefAttr.startsWith('#')) return;

		let url: URL;
		try {
			url = new URL(anchor.href, window.location.origin);
		} catch {
			return;
		}

		if (url.origin !== window.location.origin) return;
		if (/^\/api(?:-docs)?(?:\/|$)/.test(url.pathname)) return;

		event.preventDefault();
		void goto(`${url.pathname}${url.search}${url.hash}`);
	};

	doc.addEventListener('click', handleClick);
	return () => {
		doc.removeEventListener('click', handleClick);
	};
}
