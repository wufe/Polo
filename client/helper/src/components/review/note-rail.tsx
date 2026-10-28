import { INote } from '@polo/common/api/notes';
import React from 'react';

// Overlay scrollbars (macOS) take no room but are drawn over the page's right edge: the dents
// keep clear of them
const overlayScrollbar = 16;

/** The element that scrolls el into view: its nearest ancestor that scrolls up and down, or the page */
function scrollerOf(el: Element): Element {
    for (let parent = el.parentElement; parent && parent !== document.body && parent !== document.documentElement; parent = parent.parentElement) {
        if (/auto|scroll|overlay/.test(getComputedStyle(parent).overflowY) && parent.scrollHeight > parent.clientHeight + 1) return parent;
    }
    return document.scrollingElement ?? document.documentElement;
}

type TTrack = { top: number; height: number; right: number; scrollTop: number; scrollHeight: number; contentTop: number };

/**
 * trackOf is where a scroller's scrollbar runs in the window (its top and height), how far from
 * the right edge of the window its left edge is, and the scrolling: what the dents map to
 */
function trackOf(scroller: Element): TTrack | null {
    const page = scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body;
    if (page) {
        const root = document.documentElement;
        const bar = innerWidth - root.clientWidth;
        const scrolls = scroller.scrollHeight > innerHeight;
        return { top: 0, height: innerHeight, right: bar > 0 ? bar : scrolls ? overlayScrollbar : 0, scrollTop: scrollY, scrollHeight: Math.max(scroller.scrollHeight, innerHeight), contentTop: 0 };
    }
    const r = scroller.getBoundingClientRect();
    if (r.bottom <= 0 || r.top >= innerHeight || r.right <= 0 || r.left >= innerWidth) return null;
    const html = scroller as HTMLElement;
    const left = r.left + html.clientLeft + html.clientWidth;
    const bar = html.offsetWidth - html.clientWidth - html.clientLeft * 2;
    return {
        top: r.top + html.clientTop, height: html.clientHeight, right: innerWidth - left + (bar > 0 ? 0 : overlayScrollbar),
        scrollTop: html.scrollTop, scrollHeight: html.scrollHeight, contentTop: r.top + html.clientTop,
    };
}

const clamp = (value: number, min: number, max: number) => Math.max(min, Math.min(value, Math.max(min, max)));

/**
 * NoteRail is the open notes of this page as red dents on the right edge, beside the scrollbar
 * (the page's, or the one of the box that scrolls the element): each where its element is in the
 * page, as long as it is. Only the notes whose element is on the page, shown; a click scrolls it
 * into view and opens the note.
 */
export const NoteRail = ({ notes, located, active, go }: { notes: INote[]; located: Map<string, Element>; active: string | null; go: (note: INote, el: Element) => void }) => {
    const dents = notes.filter(n => !n.resolved && located.has(n.id)).flatMap(note => {
        const el = located.get(note.id)!;
        const box = el.getBoundingClientRect();
        if (box.width === 0 && box.height === 0) return [];
        const track = trackOf(scrollerOf(el));
        if (!track) return [];
        const scale = track.height / track.scrollHeight;
        const at = (box.top - track.contentTop + track.scrollTop) * scale;
        const length = clamp(box.height * scale, 4, 40);
        // At least 12px to aim at, centred on the element's place
        const hit = Math.max(12, length);
        const top = clamp(track.top + at + length / 2 - hit / 2, track.top, track.top + track.height - hit);
        return [{ note, top, hit, length, right: track.right }];
    });
    return <>{dents.map(({ note, top, hit, length, right }) =>
        <button key={note.id} className={`dent ${note.behind !== 0 ? '--old' : ''} ${active === note.id ? '--active' : ''}`}
            style={{ top, height: hit, right }} onClick={() => go(note, located.get(note.id)!)}
            title={`${note.number}. ${note.text}`} aria-label={`Note ${note.number}: go to its element`}>
            <span style={{ height: length }} />
        </button>)}</>;
};
