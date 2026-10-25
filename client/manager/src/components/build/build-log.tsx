import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';
import { ISessionLog } from '@polo/common/state/types';
import { IconArrowDown, IconChevronDown, IconChevronRight, IconClock, IconFold, IconSearch, IconTextWrap } from '../home/icons';
import { painted } from './ansi';
import { blocksOf, ILogLine, seconds, timeOfDay, TBlock } from './log-model';

type TProps = {
    logs    : ISessionLog[];
    /** The build goes on: the last command is still running and the log follows the end */
    building: boolean;
    now     : number;
    /** Shown instead of the structured log (advanced_terminal_output) */
    terminal?: React.ReactNode;
};

const tones = {
    bad : { dot: '#e07a6c', fg: '#f2a39a' },
    good: { dot: '#8fc79c', fg: '#b2e0bc' },
    warn: { dot: '#cfa86e', fg: '#d6bd92' },
    ''  : { dot: '#6b636e', fg: '#bbb4bb' },
};

type TCmd = Extract<TBlock, { kind: 'cmd' }>;

/** A row of the log as it is drawn: only the rows in view (and a few around them) are in the page */
type TRow =
    | { kind: 'polo'; key: string; block: Extract<TBlock, { kind: 'polo' }> }
    | { kind: 'head'; key: string; block: TCmd; open: boolean; running: boolean; pad: [number, number] }
    | { kind: 'line'; key: string; line: ILogLine; pad: [number, number] };

const estimates = { polo: 26, head: 40, line: 21 };

/** rowsOf lays the blocks out in rows: the lines of a command follow its head while it is open */
function rowsOf(blocks: TBlock[], q: string, open: Record<string, boolean>, building: boolean) {
    const rows: TRow[] = [];
    const last = blocks[blocks.length - 1];
    let lines = 0, matches = 0, afterCmd = false, afterOut = false;
    for (const block of blocks) {
        if (block.kind === 'out') {
            lines++;
            if (q && !block.line.text.toLowerCase().includes(q)) continue;
            if (q) matches++;
            rows.push({ kind: 'line', key: block.uuid, line: block.line, pad: [afterOut ? 0 : 4, 0] });
            afterCmd = false;
            afterOut = true;
            continue;
        }
        afterOut = false;
        if (block.kind === 'polo') {
            lines++;
            if (q && !block.text.toLowerCase().includes(q)) continue;
            if (q) matches++;
            rows.push({ kind: 'polo', key: block.uuid, block });
            afterCmd = false;
            continue;
        }
        lines += block.lines.length + 1;
        const running = building && block === last;
        const hits = q ? block.lines.filter(l => l.text.toLowerCase().includes(q)) : block.lines;
        const cmdHit = !!q && block.cmd.toLowerCase().includes(q);
        if (q && !hits.length && !cmdHit) continue;
        if (q) matches += hits.length + (cmdHit ? 1 : 0);
        const isOpen = q ? true : (open[block.uuid] ?? running);
        const shown = isOpen ? hits : [];
        // A command keeps 8px above it (4px after another command) and 4px below
        rows.push({ kind: 'head', key: `cmd:${block.uuid}`, block, open: isOpen, running, pad: [afterCmd ? 4 : 8, shown.length ? 0 : 4] });
        shown.forEach((line, i) => rows.push({ kind: 'line', key: line.uuid, line, pad: [i === 0 ? 4 : 0, i === shown.length - 1 ? 6 : 0] }));
        afterCmd = true;
    }
    return { rows, lines, matches };
}

/** BuildLog is the log of the session: Polo's steps, and each command with its output, folded once done */
export const BuildLog = ({ logs, building, now, terminal }: TProps) => {
    const [query, setQuery] = useState('');
    const [times, setTimes] = useState(true);
    const [wrap, setWrap] = useState(false);
    const [open, setOpen] = useState<Record<string, boolean>>({});
    const [follow, setFollow] = useState(true);
    const scroller = useRef<HTMLDivElement>(null);
    // Where the log last scrolled itself to while following the end
    const pinned = useRef(0);

    const blocks = useMemo(() => blocksOf(logs), [logs]);
    const q = query.trim().toLowerCase();
    const { rows, lines, matches } = useMemo(() => rowsOf(blocks, q, open, building), [blocks, q, open, building]);

    const estimateSize = useCallback((i: number) => estimates[rows[i].kind], [rows]);
    const getItemKey = useCallback((i: number) => rows[i].key, [rows]);
    const virtualizer = useVirtualizer({
        count           : rows.length,
        getScrollElement: () => scroller.current,
        estimateSize,
        getItemKey,
        overscan        : 20,
        paddingStart    : 10,
        paddingEnd      : 18,
    });

    // Rows are measured once drawn: wrapped lines change height with the width and the timestamps.
    // Forgetting the sizes is not enough: the virtualizer measures a row when it is drawn or when it
    // changes size, so the rows in the page are measured again here (else they keep the estimate).
    // getTotalSize lays the rows out with the estimates first, for resizeItem to compare with them.
    const remeasure = useCallback(() => {
        virtualizer.measure();
        virtualizer.getTotalSize();
        scroller.current?.querySelectorAll<HTMLElement>('.pb-row').forEach(row => virtualizer.resizeItem(Number(row.dataset.index), row.offsetHeight));
    }, [virtualizer]);
    useLayoutEffect(remeasure, [wrap, times, remeasure]);
    useEffect(() => {
        const el = scroller.current;
        if (!el || !wrap) return;
        let width = el.clientWidth;
        const observer = new ResizeObserver(() => {
            if (el.clientWidth === width) return;
            width = el.clientWidth;
            remeasure();
        });
        observer.observe(el);
        return () => observer.disconnect();
    }, [wrap, remeasure]);

    // Following the end: new lines scroll into view until the reader scrolls up
    useLayoutEffect(() => {
        const el = scroller.current;
        if (!el || !follow) return;
        el.scrollTop = el.scrollHeight;
        pinned.current = el.scrollTop;
    });

    const collapseAll = () => {
        const closed: Record<string, boolean> = {};
        for (const b of blocks) if (b.kind === 'cmd') closed[b.uuid] = false;
        setOpen(closed);
    };
    const ts = (when: number) => times ? timeOfDay(when) : '';
    const style = { '--ts': times ? '62px' : '0px', '--ws': wrap ? 'pre-wrap' : 'nowrap' } as React.CSSProperties;

    const draw = (row: TRow) => {
        if (row.kind === 'polo') {
            const { block } = row, tone = tones[block.tone];
            return <div className="pb-polo">
                <span className="ts">{ts(block.when)}</span>
                <span className="dot" style={{ color: tone.dot }}>●</span>
                <span className="text" style={{ color: tone.fg }}>{block.text}</span>
            </div>;
        }
        if (row.kind === 'line') {
            const { line } = row, warn = /\bwarn(ing)?\b/i.test(line.text);
            return <div className="pb-line">
                <span className="ts">{ts(line.when)}</span>
                <span className={`text ${line.stream === 'stderr' ? '--err' : ''} ${warn ? '--warn' : ''}`} title={line.stream}>{line.spans ? painted(line.spans) : line.text}</span>
            </div>;
        }
        const { block, open: isOpen, running } = row;
        const duration = (block.end ?? (running ? now : block.lines[block.lines.length - 1]?.when ?? block.when)) - block.when;
        return <button className="pb-cmd-head" onClick={() => setOpen(o => ({ ...o, [block.uuid]: !isOpen }))} aria-expanded={isOpen}>
            <span className="ts">{ts(block.when)}</span>
            {isOpen ? <IconChevronDown size={14} className="chev" /> : <IconChevronRight size={14} className="chev" />}
            {block.cut
                ? <span className="cmd --cut">Earlier lines are no longer kept</span>
                : <span className="cmd"><span className="prompt">$ </span>{block.cmd}</span>}
            <span className={`meta ${running ? '--running' : ''}`}>
                {running && <i className="spin" />}
                {running ? `running · ${Math.max(0, Math.floor(duration / 1000))}s` : `${block.lines.length} line${block.lines.length === 1 ? '' : 's'} · ${seconds(duration)}`}
            </span>
        </button>;
    };

    return <section className="pb-log" style={style}>
        <div className="pb-log-head">
            <span className="title">Build log</span>
            <span className="count">{q ? `${matches} match${matches === 1 ? '' : 'es'}` : `${lines} line${lines === 1 ? '' : 's'}`}</span>
            {!terminal && <div className="tools">
                <label className="pb-find">
                    <IconSearch size={14} />
                    <input value={query} onChange={e => setQuery(e.target.value)} placeholder="Find in log" aria-label="Find in log" />
                </label>
                <button className={`pb-toggle ${times ? '--on' : ''}`} title="Show timestamps" onClick={() => setTimes(!times)}><IconClock size={14} />Times</button>
                <button className={`pb-toggle ${wrap ? '--on' : ''}`} title="Wrap long lines" onClick={() => setWrap(!wrap)}><IconTextWrap size={14} />Wrap</button>
                <button className="pb-toggle" title="Collapse every finished command" onClick={collapseAll}><IconFold size={14} />Collapse</button>
            </div>}
        </div>

        {terminal ? <div className="pb-log-body --terminal">{terminal}</div> : <div className="pb-log-body" ref={scroller} onScroll={e => {
            const el = e.currentTarget;
            const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 30;
            // The log grew after it scrolled itself to the end: the reader did not move
            if (follow && !atBottom && el.scrollTop >= pinned.current - 1) return;
            if (atBottom !== follow) setFollow(atBottom);
        }}>
            {rows.length > 0 && <div className="pb-rows" style={{ height: virtualizer.getTotalSize() }}>
                {virtualizer.getVirtualItems().map(item => {
                    const row = rows[item.index];
                    const pad = row.kind === 'polo' ? undefined : { paddingTop: row.pad[0], paddingBottom: row.pad[1] };
                    return <div key={item.key} data-index={item.index} ref={virtualizer.measureElement} className="pb-row"
                        style={{ transform: `translateY(${item.start}px)`, ...pad }}>
                        {draw(row)}
                    </div>;
                })}
            </div>}
            {q && rows.length === 0 && <div className="pb-nomatch">Nothing in the log matches “{query.trim()}”.</div>}
            {!q && logs.length === 0 && <div className="pb-nomatch">The log is empty for now.</div>}
        </div>}

        {!terminal && !follow && <button className="pb-jump" onClick={() => setFollow(true)}>
            <IconArrowDown size={15} />{building ? 'Follow the build' : 'Jump to the end'}
        </button>}
    </section>;
};
