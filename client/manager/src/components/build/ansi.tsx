import React from 'react';

// The escape sequences, as Polo's own log strips them (pkg/logging): CSI (colours, cursor moves),
// OSC (window titles, links), and the short ones
const sequences = /\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[ -/]*[0-~])/g;
// The CSI sequences that set the colours and the weight (SGR): the others are left out
const sgr = /^\x1b\[([0-9;:]*)m$/;

/** A piece of a line, in its colours (none: as the log draws it) */
export interface ISpan {
    text  : string;
    style?: React.CSSProperties;
}

interface IStyle {
    fg?       : string;
    bg?       : string;
    bold?     : boolean;
    dim?      : boolean;
    italic?   : boolean;
    underline?: boolean;
    strike?   : boolean;
    inverse?  : boolean;
}

// The 16 colours of a terminal, in the tones of the manager: black is a grey that can be read on
// its dark background, bright black is the grey of times and details (zerolog's, for one)
const basic = [
    '#5c5560', '#e07a6c', '#8fc79c', '#d6bd92', '#8fa3c9', '#c79bb4', '#7fb5bf', '#dcd7dc',
    '#857c87', '#f2a39a', '#b2e0bc', '#e8d3a8', '#b0c0e0', '#ddb8cc', '#a6d3db', '#f6f4f6',
];
const cube = [0, 95, 135, 175, 215, 255];

const rgb = (r: number, g: number, b: number) => `rgb(${[r, g, b].map(c => Math.max(0, Math.min(255, c || 0))).join(',')})`;

/** The colour n of the 256 of xterm: the 16, a 6×6×6 cube, 24 greys */
function color256(n: number): string | undefined {
    if (!(n >= 0 && n <= 255)) return undefined;
    if (n < 16) return basic[n];
    if (n < 232) return rgb(cube[Math.floor((n - 16) / 36)], cube[Math.floor((n - 16) / 6) % 6], cube[(n - 16) % 6]);
    const grey = 8 + (n - 232) * 10;
    return rgb(grey, grey, grey);
}

/** An extended colour (38, 48): `5;n` or `2;r;g;b`, read from args; how many it took */
function extended(args: string[]): [string | undefined, number] {
    if (args[0] === '5') return [color256(Number(args[1])), 2];
    if (args[0] === '2') return [rgb(Number(args[1]), Number(args[2]), Number(args[3])), 4];
    return [undefined, 0];
}

/** apply returns style changed by the parameters of an SGR sequence */
function apply(current: IStyle, params: string): IStyle {
    const style = { ...current };
    const codes = params.split(';');
    for (let i = 0; i < codes.length; i++) {
        // The colon form (38:2::r:g:b, 38:5:n, 4:3): one parameter with its own arguments
        if (codes[i].includes(':')) {
            const [code, ...args] = codes[i].split(':');
            if (code === '38' || code === '48') {
                // 38:2:<colour space>:r:g:b, or 38:2:r:g:b
                const color = extended(args[0] === '2' && args.length > 4 ? ['2', ...args.slice(-3)] : args)[0];
                if (code === '38') style.fg = color; else style.bg = color;
            } else if (code === '4') {
                style.underline = args[0] !== '0';
            }
            continue;
        }
        const n = codes[i] === '' ? 0 : Number(codes[i]);
        if (n === 0) {
            for (const key of Object.keys(style)) delete style[key as keyof IStyle];
        } else if (n === 1) style.bold = true;
        else if (n === 2) style.dim = true;
        else if (n === 3) style.italic = true;
        else if (n === 4) style.underline = true;
        else if (n === 7) style.inverse = true;
        else if (n === 9) style.strike = true;
        else if (n === 22) style.bold = style.dim = false;
        else if (n === 23) style.italic = false;
        else if (n === 24) style.underline = false;
        else if (n === 27) style.inverse = false;
        else if (n === 29) style.strike = false;
        else if (n >= 30 && n <= 37) style.fg = basic[n - 30];
        else if (n >= 90 && n <= 97) style.fg = basic[n - 90 + 8];
        else if (n >= 40 && n <= 47) style.bg = basic[n - 40];
        else if (n >= 100 && n <= 107) style.bg = basic[n - 100 + 8];
        else if (n === 39) style.fg = undefined;
        else if (n === 49) style.bg = undefined;
        else if (n === 38 || n === 48) {
            const [color, taken] = extended(codes.slice(i + 1));
            if (n === 38) style.fg = color; else style.bg = color;
            i += taken;
        }
    }
    return style;
}

function cssOf(style: IStyle): React.CSSProperties | undefined {
    const css: React.CSSProperties = {};
    // Inverse: the text in the colour of the background (the log's when none), on the colour of the text
    const fg = style.inverse ? style.bg ?? '#141316' : style.fg;
    const bg = style.inverse ? style.fg ?? '#dcd7dc' : style.bg;
    if (fg) css.color = fg;
    if (bg) {
        css.background = bg;
        css.borderRadius = 2;
    }
    if (style.bold) css.fontWeight = 600;
    if (style.dim) css.opacity = 0.6;
    if (style.italic) css.fontStyle = 'italic';
    const lines = [style.underline && 'underline', style.strike && 'line-through'].filter(Boolean);
    if (lines.length) css.textDecorationLine = lines.join(' ');
    return Object.keys(css).length ? css : undefined;
}

/** stripANSI is text without its escape sequences */
export const stripANSI = (text: string) => text.includes('\x1b') ? text.replace(sequences, '') : text;

/**
 * spansOf cuts a line of output where its colours change; null when it has no escape sequences.
 * Each line starts plain: the tools reset their colours at the end of their lines.
 */
export function spansOf(text: string): ISpan[] | null {
    if (!text.includes('\x1b')) return null;
    const spans: ISpan[] = [];
    let style: IStyle = {}, at = 0;
    const push = (end: number) => {
        if (end > at) spans.push({ text: text.slice(at, end), style: cssOf(style) });
    };
    for (const match of text.matchAll(sequences)) {
        push(match.index);
        at = match.index + match[0].length;
        const params = match[0].match(sgr);
        if (params) style = apply(style, params[1]);
    }
    push(text.length);
    return spans;
}

/** painted draws the spans of a line */
export const painted = (spans: ISpan[]) =>
    spans.map((span, i) => span.style ? <span key={i} style={span.style}>{span.text}</span> : <React.Fragment key={i}>{span.text}</React.Fragment>);
