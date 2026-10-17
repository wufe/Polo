import React, { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { ISessionLog } from '@polo/common/state/types';
import { IconArrowDown, IconChevronDown, IconChevronRight, IconClock, IconFold, IconSearch, IconTextWrap } from '../home/icons';
import { blocksOf, seconds, timeOfDay, TBlock } from './log-model';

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

/** BuildLog is the log of the session: Polo's steps, and each command with its output, folded once done */
export const BuildLog = ({ logs, building, now, terminal }: TProps) => {
    const [query, setQuery] = useState('');
    const [times, setTimes] = useState(true);
    const [wrap, setWrap] = useState(false);
    const [open, setOpen] = useState<Record<string, boolean>>({});
    const [follow, setFollow] = useState(true);
    const scroller = useRef<HTMLDivElement>(null);
    const auto = useRef(false);

    const blocks = useMemo(() => blocksOf(logs), [logs]);
    const q = query.trim().toLowerCase();
    const last = blocks[blocks.length - 1];

    let lines = 0, matches = 0;
    const shown: { block: TBlock; lines: Extract<TBlock, { kind: 'cmd' }>['lines']; open: boolean; running: boolean }[] = [];
    for (const block of blocks) {
        if (block.kind === 'polo') {
            lines++;
            if (q && !block.text.toLowerCase().includes(q)) continue;
            if (q) matches++;
            shown.push({ block, lines: [], open: false, running: false });
            continue;
        }
        lines += block.lines.length + 1;
        const running = building && block === last;
        const hits = q ? block.lines.filter(l => l.text.toLowerCase().includes(q)) : block.lines;
        const cmdHit = !!q && block.cmd.toLowerCase().includes(q);
        if (q && !hits.length && !cmdHit) continue;
        if (q) matches += hits.length + (cmdHit ? 1 : 0);
        shown.push({ block, lines: hits, open: q ? true : (open[block.uuid] ?? running), running });
    }

    // Following the end: new lines scroll into view until the reader scrolls up
    useLayoutEffect(() => {
        const el = scroller.current;
        if (!el || !follow) return;
        auto.current = true;
        el.scrollTop = el.scrollHeight;
    });

    const collapseAll = () => {
        const closed: Record<string, boolean> = {};
        for (const b of blocks) if (b.kind === 'cmd') closed[b.uuid] = false;
        setOpen(closed);
    };
    const ts = (when: number) => times ? timeOfDay(when) : '';
    const style = { '--ts': times ? '62px' : '0px', '--ws': wrap ? 'pre-wrap' : 'nowrap' } as React.CSSProperties;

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
            if (auto.current) {
                auto.current = false;
                return;
            }
            const el = e.currentTarget;
            const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 30;
            if (atBottom !== follow) setFollow(atBottom);
        }}>
            {shown.map(({ block, lines, open: isOpen, running }) => {
                if (block.kind === 'polo') {
                    const tone = tones[block.tone];
                    return <div key={block.uuid} className="pb-polo">
                        <span className="ts">{ts(block.when)}</span>
                        <span className="dot" style={{ color: tone.dot }}>●</span>
                        <span className="text" style={{ color: tone.fg }}>{block.text}</span>
                    </div>;
                }
                const duration = (block.end ?? (running ? now : block.lines[block.lines.length - 1]?.when ?? block.when)) - block.when;
                return <div key={block.uuid} className="pb-cmd">
                    <button className="pb-cmd-head" onClick={() => setOpen({ ...open, [block.uuid]: !isOpen })} aria-expanded={isOpen}>
                        <span className="ts">{ts(block.when)}</span>
                        {isOpen ? <IconChevronDown size={14} className="chev" /> : <IconChevronRight size={14} className="chev" />}
                        <span className="cmd"><span className="prompt">$ </span>{block.cmd}</span>
                        <span className={`meta ${running ? '--running' : ''}`}>
                            {running && <i className="spin" />}
                            {running ? `running · ${Math.max(0, Math.floor(duration / 1000))}s` : `${block.lines.length} line${block.lines.length === 1 ? '' : 's'} · ${seconds(duration)}`}
                        </span>
                    </button>
                    {isOpen && <div className="pb-cmd-lines">
                        {lines.map(l => {
                            const warn = /\bwarn(ing)?\b/i.test(l.text);
                            return <div key={l.uuid} className="pb-line">
                                <span className="ts">{ts(l.when)}</span>
                                <span className={`text ${l.stream === 'stderr' ? '--err' : ''} ${warn ? '--warn' : ''}`} title={l.stream}>{l.text}</span>
                            </div>;
                        })}
                    </div>}
                </div>;
            })}
            {q && shown.length === 0 && <div className="pb-nomatch">Nothing in the log matches “{query.trim()}”.</div>}
            {!q && logs.length === 0 && <div className="pb-nomatch">The log is empty for now.</div>}
        </div>}

        {!terminal && !follow && <button className="pb-jump" onClick={() => setFollow(true)}>
            <IconArrowDown size={15} />{building ? 'Follow the build' : 'Jump to the end'}
        </button>}
    </section>;
};
