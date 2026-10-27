import React, { useEffect, useRef, useState } from 'react';

// The line hovered, and the panel it's in (the message is as wide)
type TShown = { message: string; anchor: DOMRect; frame: DOMRect };

// Hovered this long, a message shows in full; left, it goes after a moment (time to reach it)
const showDelay = 300;
const hideDelay = 150;

export type TPeek = ReturnType<typeof usePeek>;

/**
 * usePeek is the full commit message shown over its line: one at a time, kept while the
 * pointer is on the line or on the message itself.
 */
export function usePeek() {
    const [shown, setShown] = useState<TShown | null>(null);
    const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
    const clear = () => clearTimeout(timer.current);
    useEffect(() => clear, []);
    return {
        shown,
        show: (message: string, line: HTMLElement, delay = showDelay) => {
            clear();
            const anchor = line.getBoundingClientRect(), frame = (line.closest('.panel') ?? line).getBoundingClientRect();
            timer.current = setTimeout(() => setShown({ message, anchor, frame }), delay);
        },
        hide: () => {
            clear();
            timer.current = setTimeout(() => setShown(null), hideDelay);
        },
        keep: clear,
        close: () => {
            clear();
            setShown(null);
        },
    };
}

const subjectOf = (message: string) => message.split('\n')[0];
const bodyOf = (message: string) => message.split('\n').slice(1).join('\n').trim();

// A line that starts something of its own: a list item, indented text
const startsOwnLine = /^(\s|[-*•+] |\d+[.)] )/;
// A trailer: Refs: …, Co-Authored-By: …
const trailer = /^[A-Za-z][\w-]*: /;

/**
 * reflow joins the lines a commit body was wrapped at (72 columns, as git's convention), so
 * that it wraps to the width it's shown at: paragraphs, list items and trailers stay apart.
 */
export function reflow(body: string): string {
    return body.split(/\n\s*\n/).map(paragraph => {
        const lines = paragraph.split('\n');
        if (lines.every(line => trailer.test(line))) return paragraph;
        return lines.reduce((text, line) => !text ? line : startsOwnLine.test(line) ? `${text}\n${line}` : `${text} ${line.trim()}`, '');
    }).join('\n\n');
}

/**
 * CommitMessage is a commit's subject on one line, cut short where it doesn't fit: hovered
 * (or clicked, on a touch screen), the whole message shows over it, when there is more.
 */
export const CommitMessage = ({ message, className, peek }: { message: string; className: string; peek: TPeek }) => {
    const ref = useRef<HTMLSpanElement>(null);
    const more = () => {
        const line = ref.current;
        return !!line && (line.scrollWidth > line.clientWidth || bodyOf(message) !== '');
    };
    return <span ref={ref} className={`${className} --peekable`}
        onMouseEnter={() => { if (more()) peek.show(message, ref.current!); }}
        onMouseLeave={peek.hide}
        onClick={() => {
            if (peek.shown?.message === message) peek.close();
            else if (more()) peek.show(message, ref.current!, 0);
        }}>
        {subjectOf(message)}
    </span>;
};

/**
 * Peek is the message in full, laid over its line, as wide as the panel: it grows down, or
 * up when there's more room above, and scrolls when it's longer than the window.
 */
export const Peek = ({ peek }: { peek: TPeek }) => {
    if (!peek.shown) return null;
    const { message, anchor, frame } = peek.shown;
    const width = Math.min(frame.width, window.innerWidth - 16);
    const left = Math.max(8, Math.min(frame.left, window.innerWidth - width - 8));
    const below = window.innerHeight - anchor.top, above = anchor.bottom;
    const down = below >= 240 || below >= above;
    const style: React.CSSProperties = down
        ? { left, width, top: anchor.top - 5, maxHeight: below - 3 }
        : { left, width, bottom: window.innerHeight - anchor.bottom - 5, maxHeight: above - 3 };
    const body = reflow(bodyOf(message));
    return <div className="peek" role="tooltip" style={style} onMouseEnter={peek.keep} onMouseLeave={peek.hide} onClick={peek.close}>
        <span className="subject">{subjectOf(message)}</span>
        {body && <span className="body">{body}</span>}
    </div>;
};
