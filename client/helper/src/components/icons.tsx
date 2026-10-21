import React from 'react';

// Inline icons (Tabler style): the helper loads nothing into the page it is injected in
const paths: Record<string, string[]> = {
    branch: ['M5 18a2 2 0 1 0 4 0a2 2 0 1 0 -4 0', 'M5 6a2 2 0 1 0 4 0a2 2 0 1 0 -4 0', 'M15 6a2 2 0 1 0 4 0a2 2 0 1 0 -4 0', 'M7 8v8', 'M9 18h6a2 2 0 0 0 2 -2v-5', 'M14 14l3 -3l3 3'],
    up: ['M6 15l6 -6l6 6'],
    down: ['M6 9l6 6l6 -6'],
    right: ['M9 6l6 6l-6 6'],
    arrow: ['M5 12h14', 'M13 18l6 -6', 'M13 6l6 6'],
    back: ['M5 12h14', 'M5 12l6 6', 'M5 12l6 -6'],
    clipboard: ['M9 5h-2a2 2 0 0 0 -2 2v12a2 2 0 0 0 2 2h10a2 2 0 0 0 2 -2v-12a2 2 0 0 0 -2 -2h-2', 'M9 3m0 2a2 2 0 0 1 2 -2h2a2 2 0 0 1 2 2v0a2 2 0 0 1 -2 2h-2a2 2 0 0 1 -2 -2z'],
    check: ['M5 12l5 5l10 -10'],
    link: ['M9 15l6 -6', 'M11 6l.463 -.536a5 5 0 0 1 7.071 7.072l-.534 .464', 'M13 18l-.397 .534a5.068 5.068 0 0 1 -7.127 0a4.972 4.972 0 0 1 0 -7.071l.524 -.463'],
    logs: ['M14 3v4a1 1 0 0 0 1 1h4', 'M17 21h-10a2 2 0 0 1 -2 -2v-14a2 2 0 0 1 2 -2h7l5 5v11a2 2 0 0 1 -2 2z', 'M9 9h1', 'M9 13h6', 'M9 17h6'],
    exit: ['M14 8v-2a2 2 0 0 0 -2 -2h-7a2 2 0 0 0 -2 2v12a2 2 0 0 0 2 2h7a2 2 0 0 0 2 -2v-2', 'M9 12h12l-3 -3', 'M18 15l3 -3'],
};

export type TIconName = keyof typeof paths;

export const Icon = ({ name, className = '' }: { name: TIconName; className?: string }) =>
    <svg className={`icon ${className}`} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2}
        strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        {paths[name].map((d, i) => <path key={i} d={d} />)}
    </svg>;

// The viewBox is the drawing itself (x 0-46, y 6-27): with margins, it showed off center
export const PoloMark = ({ width = 17 }: { width?: number }) =>
    <svg width={width} height={Math.round(width * 21 / 46)} viewBox="0 6 46 21" aria-label="Polo">
        <polygon points="0,27 10,13 13,17 19,6 24,14 29,9 35,17 39,12 46,22 41,20 35,24 30,18 25,24 19,16 14,26 10,20 5,27" fill="#f6f4f6" />
    </svg>;
