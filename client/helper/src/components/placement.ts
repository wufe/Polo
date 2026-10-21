/**
 * Where the helper sits: a corner of the window, and how far from it it was dragged, beyond the
 * padding (0, 0 is the corner itself, padding included). It is kept per site, in localStorage.
 */
export type TPlacement = { x: 'left' | 'right'; y: 'top' | 'bottom'; dx: number; dy: number };

/** The helper never gets closer than this to the edges of the window */
export const padding = 16;

const storageKey = 'polo-helper-placement';

/** loadPlacement returns the placement the helper was dropped at, the configured corner otherwise */
export function loadPlacement(fallback: Pick<TPlacement, 'x' | 'y'>): TPlacement {
    try {
        const p = JSON.parse(localStorage.getItem(storageKey) ?? 'null');
        if (p && (p.x === 'left' || p.x === 'right') && (p.y === 'top' || p.y === 'bottom') && Number.isFinite(p.dx) && Number.isFinite(p.dy)) {
            return { x: p.x, y: p.y, dx: Math.max(0, p.dx), dy: Math.max(0, p.dy) };
        }
    } catch {
        // No storage (a private window, blocked site data): the configured corner
    }
    return { ...fallback, dx: 0, dy: 0 };
}

export function savePlacement(placement: TPlacement) {
    try {
        localStorage.setItem(storageKey, JSON.stringify(placement));
    } catch {
        // It stays where it is until the page reloads
    }
}

/** The window, without its scrollbars: what position: fixed is measured against */
const windowSize = () => ({ width: document.documentElement.clientWidth, height: document.documentElement.clientHeight });

const clamp = (value: number, min: number, max: number) => Math.max(min, Math.min(value, Math.max(min, max)));

/**
 * placeHost puts the host at its placement, kept inside the window minus the padding: a window
 * too small for the distance shows it closer to its corner (the placement itself does not change).
 * Tucked (hidden), it sits against the side of its corner, at the same height.
 */
export function placeHost(host: HTMLElement, placement: TPlacement, tucked = false) {
    const { width, height } = host.getBoundingClientRect();
    const win = windowSize();
    const dx = clamp(placement.dx, 0, win.width - 2 * padding - width);
    const dy = clamp(placement.dy, 0, win.height - 2 * padding - height);
    Object.assign(host.style, {
        left: '', right: '', top: '', bottom: '',
        [placement.x]: tucked ? '0px' : `${padding + dx}px`,
        [placement.y]: `${padding + dy}px`,
    });
}

const hiddenKey = 'polo-helper-hidden';

/** loadHidden tells whether the helper was tucked into the edge on this site */
export function loadHidden() {
    try {
        return localStorage.getItem(hiddenKey) === '1';
    } catch {
        return false;
    }
}

export function saveHidden(hidden: boolean) {
    try {
        if (hidden) localStorage.setItem(hiddenKey, '1');
        else localStorage.removeItem(hiddenKey);
    } catch {
        // It stays so until the page reloads
    }
}

/** moveHost puts the host's top left corner at left, top (while dragging), inside the padding */
export function moveHost(host: HTMLElement, left: number, top: number, width: number, height: number) {
    const win = windowSize();
    Object.assign(host.style, {
        right: '', bottom: '',
        left: `${clamp(left, padding, win.width - padding - width)}px`,
        top: `${clamp(top, padding, win.height - padding - height)}px`,
    });
}

/** placementAt is the placement of a box at rect: the corner nearest to its center, and its distance */
export function placementAt(rect: DOMRect): TPlacement {
    const win = windowSize();
    const x = rect.left + rect.width / 2 < win.width / 2 ? 'left' : 'right';
    const y = rect.top + rect.height / 2 < win.height / 2 ? 'top' : 'bottom';
    return {
        x, y,
        dx: Math.max(0, Math.round(x === 'left' ? rect.left - padding : win.width - rect.right - padding)),
        dy: Math.max(0, Math.round(y === 'top' ? rect.top - padding : win.height - rect.bottom - padding)),
    };
}
