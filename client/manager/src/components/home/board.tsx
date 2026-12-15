import React, { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { IGraph, IGraphCommit, ISession } from '@polo/common/state/types';
import {
    IconAlertTriangle, IconArrowsExchange, IconArrowUpRight, IconBox, IconChevronDown, IconChevronUp, IconDots, IconEye, IconGitBranch,
    IconGitMerge, IconLoader2, IconTag, IconX,
} from './icons';
import { MenuTarget } from './menu';
import {
    colors, elapsed, firstLine, IBoardSession, IRefModel, laneChrome, laneLeft, narrowBoard, prefixes, rel, rowHeight,
    short, tickLabel, ticks, timeLeft, TRow, X,
} from './model';
import { useBuildProgress } from './progress';

type TProps = {
    graph       : IGraph | undefined;
    graphError  : string | null;
    models      : IRefModel[];
    branchModels: IRefModel[];
    rows        : TRow[];
    height      : number;
    liveRows    : number;
    view        : 'Branches' | 'Tags';
    liveOnly    : boolean;
    prefix      : string | null;
    showOld     : boolean;
    selectedRef : string | null;
    builder     : boolean;
    now         : number;
    onView      : (view: 'Branches' | 'Tags') => void;
    onLiveOnly  : () => void;
    onPrefix    : (prefix: string | null) => void;
    onShowOld   : () => void;
    onOpen      : (ref: string | null, hash: string, commit?: IGraphCommit) => void;
    onEnter     : (s: IBoardSession) => void;
    onWatch     : (s: IBoardSession) => void;
    /** Switch to a session waiting for a confirmation */
    onSwitch    : (s: IBoardSession) => void;
    onFailure   : (f: ISession) => void;
    /** Dismiss failures (acknowledge them): they leave the board and stay in the failures list */
    onDismiss   : (failures: ISession[]) => void;
    /** A dismissal is on its way */
    dismissing  : boolean;
    onMenu      : (target: MenuTarget) => void;
};

// Below this width the page scrolls instead of the board (as in the stylesheet)
const phone = 640;

export const Board = (props: TProps) => {
    const { graph, rows, view } = props;
    const boardRef = useRef<HTMLDivElement>(null);
    const scrollRef = useRef<HTMLDivElement>(null);
    const [width, setWidth] = useState(1200);
    const [scrollMax, setScrollMax] = useState<number | null>(440);
    const [hover, setHover] = useState<string | null>(null);

    // The board fills the window below it; the lanes need its width
    useLayoutEffect(() => {
        const measure = () => {
            if (boardRef.current) setWidth(boardRef.current.offsetWidth);
            if (scrollRef.current) {
                const top = scrollRef.current.getBoundingClientRect().top + window.scrollY;
                setScrollMax(window.innerWidth <= phone ? null : Math.max(150, Math.round(window.innerHeight - top - 16)));
            }
        };
        measure();
        const observer = new ResizeObserver(measure);
        if (boardRef.current) observer.observe(boardRef.current);
        window.addEventListener('resize', measure);
        return () => {
            observer.disconnect();
            window.removeEventListener('resize', measure);
        };
    }, []);

    const wide = width >= narrowBoard;
    const laneW = Math.max(200, width - laneChrome);
    const cols = wide ? '300px minmax(0,1fr) 250px' : 'minmax(0,1fr) auto';
    const focus = hover && hover !== props.graph?.main ? hover : (props.selectedRef && props.selectedRef !== props.graph?.main ? props.selectedRef : null);

    const branchCount = graph?.refs.filter(r => r.kind === 'branch').length ?? 0;
    const tagCount = graph?.refs.filter(r => r.kind === 'tag').length ?? 0;
    const chips = graph ? prefixes(graph) : [];
    // The tags of the commits of main, shown under its dots
    const tagsByCommit = useMemo(() => {
        const map = new Map<string, string>();
        for (const r of graph?.refs ?? []) if (r.kind === 'tag' && !map.has(r.head)) map.set(r.head, r.name);
        return map;
    }, [graph]);

    const overlay = wide && view === 'Branches' ? <Overlay rows={rows} laneW={laneW} focus={focus} height={props.height} /> : null;

    return <>
        <div className="ph-toolbar">
            <div className="ph-toolbar-left">
                <div className="ph-tabs">
                    {(['Branches', 'Tags'] as const).map(v =>
                        <button key={v} className={`ph-tab ${view === v ? '--on' : ''}`} onClick={() => props.onView(v)}>
                            {v === 'Branches' ? <IconGitBranch className="icon" size={15} /> : <IconTag className="icon" size={15} />}
                            {v}<span className="count">{v === 'Branches' ? branchCount : tagCount}</span>
                        </button>)}
                </div>
                <button className={`ph-live ${props.liveOnly ? '--on' : ''}`} onClick={props.onLiveOnly}>
                    <span className="ph-ring-ok" />Live only<span className="count">{props.liveRows}</span>
                </button>
                {view === 'Branches' && chips.length > 1 && <>
                    <span className="ph-vsep" />
                    <div className="ph-chips">
                        {chips.map(([p, n]) => {
                            const on = (p === 'all' && !props.prefix) || props.prefix === p;
                            return <button key={p} className={`ph-chip ${on ? '--on' : ''}`} onClick={() => props.onPrefix(p === 'all' ? null : p)}>
                                {p === 'all' || p === 'other' ? p : p + '/'}<span className="count">{n}</span>
                            </button>;
                        })}
                    </div>
                </>}
            </div>
            <div className="ph-legend">
                <span><i style={{ borderColor: colors.running }} />running</span>
                <span><i style={{ borderColor: colors.building, borderStyle: 'dashed' }} />building</span>
                <span><i style={{ borderColor: colors.failed }} />failed</span>
            </div>
        </div>

        <div className="ph-board" ref={boardRef}>
            <div className="ph-grid ph-board-head" style={{ gridTemplateColumns: cols }}>
                <span className="ph-eyebrow">{view === 'Tags' ? 'Tag' : 'Branch'}</span>
                {wide && <div className="ph-ticks ph-eyebrow">
                    {ticks.map(h => <span key={h} style={{ left: X(h) + '%', color: h === 0 ? '#bbb4bb' : undefined }}>{tickLabel(h, props.now)}</span>)}
                </div>}
                <span className="ph-eyebrow">Session</span>
            </div>
            <div className="ph-scroll" ref={scrollRef} style={{ maxHeight: scrollMax ?? undefined }}>
                {overlay}
                {!graph && <div className="ph-empty">{props.graphError ? `The history of the repository could not be read (${props.graphError}).` : 'Reading the history of the repository…'}</div>}
                {graph && rows.map(row => {
                    switch (row.type) {
                        case 'section':
                            return <Section key={row.key} row={row} showOld={props.showOld} onToggle={props.onShowOld} />;
                        case 'ref':
                            return <RefRow key={row.key} row={row} {...props} cols={cols} wide={wide} hover={hover} focus={focus}
                                setHover={setHover} tagsByCommit={tagsByCommit} />;
                        case 'session':
                            return <SessionRow key={row.key} row={row} {...props} cols={cols} wide={wide} hover={hover} setHover={setHover} />;
                        case 'failures':
                            return <FailuresRow key={row.key} row={row} {...props} cols={cols} wide={wide} hover={hover} setHover={setHover} />;
                        case 'failure':
                            return <FailureRow key={row.key} row={row} {...props} cols={cols} wide={wide} hover={hover} setHover={setHover} />;
                    }
                })}
                {graph && rows.length === 0 && <div className="ph-empty">No live sessions. Pick a branch or paste a commit above.</div>}
            </div>
        </div>
    </>;
};

const Section = ({ row, showOld, onToggle }: { row: Extract<TRow, { type: 'section' }>; showOld: boolean; onToggle: () => void }) =>
    <div className={`ph-section ${row.older ? '--older' : ''}`}>
        <span className="dot" style={{ background: row.dot }} />
        <span>{row.label}</span>
        <span className="count">{row.count}</span>
        {row.older && <>
            <button className="toggle" onClick={onToggle}>
                {showOld ? 'Hide' : 'Show'}{showOld ? <IconChevronUp size={12} /> : <IconChevronDown size={12} />}
            </button>
            {!showOld && <span className="hint">No commits in the last 7 days</span>}
        </>}
    </div>;

type TRowProps = TProps & {
    cols    : string;
    wide    : boolean;
    hover   : string | null;
    setHover: (name: string | null) => void;
};

// The x of a session on the lane of its ref
const sessionX = (model: IRefModel, s: IBoardSession) => model.commits.find(c => c.hash === s.hash)?.x ?? X(s.hours);

// Why the watch does not build a commit again, if it does not: it changes nothing under the
// application's paths, or only files its watch_ignore lists
const notBuilt = (c: IGraphCommit) => c.touchesPaths === false ? 'no changes under paths' : c.watchIgnored ? 'only ignored files changed' : null;

// The session of a ref serves its head as it is when the watch builds none of the commits after
// the session's: why, or null when it does not
function servesHead(model: IRefModel, primary: IBoardSession | undefined) {
    if (!primary || model.isTag) return null;
    const at = model.commits.findIndex(c => c.hash === primary.hash);
    const after = model.commits.slice(at + 1);
    if (at < 0 || after.length === 0) return null;
    const reasons = new Set(after.map(notBuilt));
    if (reasons.has(null)) return null;
    return reasons.size === 1 ? [...reasons][0] : 'nothing to build';
}

function primaryOf(model: IRefModel) {
    const replacement = model.sessions.find(s => s.replaces);
    if (model.isTag) return model.sessions[0];
    return model.sessions.find(s => !s.alias && !s.replaces && s.session.checkout === model.name)
        ?? (!replacement ? model.sessions.find(s => !s.alias && s.session.checkout === model.name) : undefined);
}

const RefRow = (p: TRowProps & { row: Extract<TRow, { type: 'ref' }>; focus: string | null; tagsByCommit: Map<string, string> }) => {
    const { row, wide, hover } = p;
    const m = row.model;
    const head = m.head;
    const replacement = m.sessions.find(s => s.replaces);
    const primary = primaryOf(m);
    const fail = m.failures[0];
    const sessions = m.sessions.filter(s => !s.replaces).length;
    const headFree = !m.sessions.some(s => s.hash === head.hash);
    const failedAtHead = fail && fail.commitID === head.hash;
    const status = sessions ? `${sessions} session${sessions > 1 ? 's' : ''}` : fail ? 'Build failed' : 'No session';
    const statusColor = sessions ? '#bbb4bb' : fail ? colors.failed : '#756c75';
    const headWaits = m.sessions.some(s => s.hash === head.hash && s.state === 'waiting');
    const servedAsIs = headFree ? servesHead(m, primary) : null;
    const meta = servedAsIs ? `head ${short(head.hash)} · ${servedAsIs}, served by ${short(primary!.hash)}`
        : headFree ? `head ${short(head.hash)} · ${rel(head.hours)}` : headWaits ? `head ${short(head.hash)} waits for a switch` : `head ${short(head.hash)} is live`;
    const replacementProgress = useBuildProgress(replacement?.uuid, !!replacement && replacement.state === 'building');
    const faded = hover && hover !== m.name && !(m.isMain && hover);
    const selected = p.selectedRef === m.name;
    const open = (hash: string) => p.onOpen(m.name, hash);
    const icon = m.isTag ? <IconTag className="icon" size={16} style={{ color: m.lane }} /> : <IconGitBranch className="icon" size={16} style={{ color: m.stale ? '#6b636e' : m.lane }} />;
    const muted = m.ref.merged && !m.isMain && !m.isTag;

    let junction: { x: number; color: string; label: string } | null = null;
    if (m.isMain && p.focus) {
        const focused = p.branchModels.find(b => b.name === p.focus);
        if (focused && focused.forkX != null && !focused.stale) junction = { x: focused.forkX, color: focused.lane, label: 'from ' + short(focused.forkHash) };
    }

    return <div
        className={`ph-grid ph-row ${selected ? '--sel' : ''} ${row.sticky ? '--sticky' : ''}`}
        style={{ gridTemplateColumns: p.cols }}
        onClick={() => open(primary?.hash ?? fail?.commitID ?? head.hash)}
        onMouseEnter={() => hover !== m.name && p.setHover(m.name)}
        onMouseLeave={() => p.setHover(null)}>
        <div className="ph-ref-name">
            {icon}
            <div className="ph-ref-text">
                <div className="ph-ref-line">
                    <span className="ph-ref-title ph-reveal" style={{ color: muted || m.stale ? '#a199a1' : undefined }}>{m.name}</span>
                    {m.ref.watched && <span className="ph-badge"><IconEye className="icon" />watched</span>}
                    {muted && <span className="ph-badge"><IconGitMerge className="icon" />merged</span>}
                </div>
                <span className="ph-ref-sub ph-reveal">{m.isTag ? `${short(head.hash)} · ${firstLine(head.message)}` : firstLine(head.message)}</span>
            </div>
        </div>

        {wide && <div className="ph-lane" style={{ opacity: faded ? 0.45 : 1 }}>
            {m.isMain && m.commits.length > 0 && <>
                <span className="tail" style={{ right: (100 - m.commits[0].x) + '%' }} />
                <span className="mainline" style={{ left: m.commits[0].x + '%', right: (100 - head.x) + '%', height: hover === m.name ? 3 : 1.5 }} />
            </>}
            {junction && <>
                <span className="junction" style={{ left: junction.x + '%', borderColor: junction.color }} />
                <span className="junction-label" style={{ left: junction.x + '%', color: junction.color }}>{junction.label}</span>
            </>}
            {m.stale && <span className="stale">last commit {rel(head.hours)}</span>}
            {replacement && primary && (() => {
                const a = sessionX(m, primary), b = sessionX(m, replacement);
                return <>
                    <span className="swap" style={{ left: Math.min(a, b) + '%', width: Math.abs(b - a) + '%' }} />
                    <span className="swap-label" style={{ left: (a + b) / 2 + '%', background: selected ? '#222024' : '#18171a' }}>
                        hot swap · {replacement.state === 'building' ? replacementProgress.phase.short : replacement.state === 'waiting' ? 'waiting' : 'ready'}
                    </span>
                </>;
            })()}
            {/* The halos cut the lines under the commits, under all of them: a commit close to the next
                one stays whole (a halo drawn with each commit cut the one before into a crescent) */}
            {!m.stale && m.commits.map(c => {
                const size = c.hash === head.hash && !m.ref.mergedAt ? 13 : 10;
                return <span key={'h' + c.hash} className="halo" style={{ left: c.x + '%', width: size + 6, height: size + 6 }} />;
            })}
            {!m.stale && m.commits.map(c => {
                const isHead = c.hash === head.hash && !m.ref.mergedAt;
                // A merge is a ring: hollow, it shows the commits it overlaps
                const fill = c.merge ? 'transparent' : isHead ? '#f2f0f2' : m.lane;
                const size = isHead ? 13 : 10;
                const tag = m.isMain ? p.tagsByCommit.get(c.hash) : undefined;
                // Outside the application's paths, or only files its watch_ignore lists: a watched
                // branch is not built again for it
                const skipped = notBuilt(c);
                return <React.Fragment key={c.hash}>
                    <button className="commit" title={`${short(c.hash)} · ${firstLine(c.message)}${skipped ? ' · ' + skipped : ''}`}
                        style={{ left: c.x + '%', width: size, height: size, background: fill, borderColor: c.merge || isHead ? m.lane : fill, opacity: skipped ? 0.4 : undefined }}
                        onClick={e => { e.stopPropagation(); open(c.hash); }} />
                    {tag && <span className="tag-label" style={{ left: c.x + '%' }}><IconTag className="icon" />{tag}</span>}
                </React.Fragment>;
            })}
            {m.sessions.filter(s => s !== primary).map(s => <Marker key={s.uuid} s={s} x={sessionX(m, s)} label={s.alias} />)}
            {fail && <span className="marker" style={{ left: X(hoursOf(fail, p.now)) + '%', borderColor: colors.failed }} />}
            {primary && <Marker s={primary} x={sessionX(m, primary)} primary />}
        </div>}

        <div className="ph-right">
            <div className="ph-state">
                <span className="status" style={{ color: statusColor }}>{status}</span>
                <span className="meta" style={{ color: '#756c75' }}>{meta}</span>
            </div>
            <button className="ph-act" style={{ visibility: headFree && p.builder ? 'visible' : 'hidden' }}
                onClick={e => { e.stopPropagation(); open(head.hash); }}>
                {failedAtHead ? 'Retry' : 'Create'} <IconBox className="icon" />
            </button>
            <span className="ph-spacer" />
        </div>
    </div>;
};

const hoursOf = (f: ISession, now: number) => (now - Date.parse(f.commitDate)) / 3600e3;

const Marker = ({ s, x, primary, label }: { s: IBoardSession; x: number; primary?: boolean; label?: boolean }) => {
    const building = s.state === 'building';
    const color = building ? colors.building : s.state === 'waiting' ? colors.waiting : colors.running;
    return <>
        <span className={`marker ${primary ? '--primary' : ''} ${building ? '--building' : ''}`} style={{ left: x + '%', borderColor: color }} />
        {label && <span className="marker-label" style={{ left: x + '%', color }}>{s.name}</span>}
    </>;
};

const SessionRow = (p: TRowProps & { row: Extract<TRow, { type: 'session' }> }) => {
    const { row, wide } = p;
    const m = row.model, s = row.session;
    const building = s.state === 'building';
    const progress = useBuildProgress(s.uuid, building);
    const index = m.commits.findIndex(c => c.hash === s.hash);
    const behind = index < 0 ? -1 : m.commits.length - 1 - index;
    const beingReplaced = !row.replacement && m.sessions.some(o => o.replaces === s.uuid);
    const waiting = s.state === 'waiting';
    const waitedOn = beingReplaced && m.sessions.some(o => o.replaces === s.uuid && o.state === 'waiting');
    const message = m.commits[index]?.message ?? s.session.commitMessage;
    const relation = m.isTag ? '· built from tag'
        : s.alias ? '· built from a bare commit'
        : row.replacement ? (waiting ? '· built, it replaces it once you switch' : '· will replace it on the new head')
        : waitedOn ? '· serving until you switch'
        : beingReplaced ? '· serving until the replacement is ready'
        : behind === 0 ? '· at head'
        : behind > 0 ? `· ${behind} behind head`
        : '· not on this branch anymore';
    const late = s.state === 'running' && !row.replacement && !s.alias && !beingReplaced && behind > 0;
    const ring = s.state === 'running' ? colors.running : s.state === 'degraded' ? colors.failed : waiting ? colors.waiting : colors.building;
    const x = sessionX(m, s);
    const tieH = Math.max(0, row.y - row.parentY - 23);
    const status = building ? progress.phase.label : waiting ? 'Waiting'
        : s.state === 'degraded' ? 'Degraded' : s.state === 'stopping' ? 'Stopping' : 'Running';
    const meta = building ? `${elapsed(s.elapsed)} elapsed` : waiting ? (p.builder ? 'for your switch' : 'for a builder')
        : s.state === 'degraded' ? 'health check failing' : s.state === 'stopping' ? 'stopping' : timeLeft(s.secs);
    const metaColor = s.state === 'running' && s.secs != null && s.secs < 300 ? colors.failed : '#a199a1';
    const act = s.state === 'running'
        ? { label: 'Open app', icon: <IconArrowUpRight className="icon" />, cls: '--running', run: () => p.onEnter(s) }
        : waiting && p.builder ? { label: 'Switch', icon: <IconArrowsExchange className="icon" />, cls: '--waiting', run: () => p.onSwitch(s) }
        : { label: 'Watch', icon: <IconEye className="icon" />, cls: '--building', run: () => p.onWatch(s) };
    const faded = p.hover && p.hover !== m.name;

    return <div
        className={`ph-grid ph-sub ${row.replacement ? '--replacement' : ''}`}
        style={{ gridTemplateColumns: p.cols, height: row.replacement ? 40 : 46 }}
        onClick={() => p.onOpen(m.isTag ? null : m.name, s.hash)}
        onMouseEnter={() => p.hover !== m.name && p.setHover(m.name)}
        onMouseLeave={() => p.setHover(null)}>
        <div className="ph-sub-name">
            <span className={`ph-ring ${building ? '--building' : waiting ? '--waiting' : ''}`} style={{ borderColor: ring }} />
            <span className="ph-sub-title">{row.replacement ? '↳ Replacement' : s.alias ? s.name : 'Session'}</span>
            <span className="ph-sub-id">{s.id}</span>
            <span className="ph-sub-rel ph-reveal" style={{ color: late ? colors.failed : '#8b828b' }}>{relation} · {s.sha} “{firstLine(message)}”</span>
        </div>
        {wide && <div className="ph-lane" style={{ opacity: faded ? 0.45 : 1 }}>
            <span className="tie" style={{ left: x + '%', bottom: 'calc(50% + 10px)', height: tieH, borderLeft: `${p.hover === m.name ? 2 : 1}px dotted ${ring}` }} />
            <span className="sha" style={{ left: x + '%', borderColor: ring, borderStyle: building ? 'dashed' : 'solid', color: ring }}>{s.sha}</span>
        </div>}
        <div className="ph-right">
            <div className="ph-state">
                <span className="status" style={{ color: s.state === 'running' ? colors.running : s.state === 'degraded' ? colors.failed : waiting ? colors.waiting : colors.building }}>{status}</span>
                <span className="meta" style={{ color: metaColor }}>{meta}</span>
            </div>
            <button className={`ph-act --sub ${act.cls}`} style={{ visibility: s.state === 'stopping' ? 'hidden' : 'visible' }}
                onClick={e => { e.stopPropagation(); act.run(); }} aria-label={act.label}><span className="label">{act.label}</span>{act.icon}</button>
            <button className="ph-more" title="Session options" onClick={e => {
                e.stopPropagation();
                p.onMenu({ kind: 'session', uuid: s.uuid, rect: e.currentTarget.getBoundingClientRect() });
            }}><IconDots className="icon" /></button>
        </div>
    </div>;
};

const FailureRow = (p: TRowProps & { row: Extract<TRow, { type: 'failure' }> }) => {
    const { row, wide } = p;
    const m = row.model, f = row.failure;
    const x = m.commits.find(c => c.hash === f.commitID)?.x ?? X(hoursOf(f, p.now));
    const tieH = Math.max(0, row.y - row.parentY - 23);
    const when = rel((p.now - Date.parse(f.createdAt)) / 3600e3);
    const reason = f.killReason === 'healthcheck_failed' ? 'health check never passed' : f.killReason === 'build_failed' ? 'the build failed' : 'it did not start';
    const faded = p.hover && p.hover !== m.name;
    return <div
        className="ph-grid ph-sub"
        style={{ gridTemplateColumns: p.cols, height: 46 }}
        onClick={() => p.onOpen(m.isTag ? null : m.name, f.commitID)}
        onMouseEnter={() => p.hover !== m.name && p.setHover(m.name)}
        onMouseLeave={() => p.setHover(null)}>
        <div className="ph-sub-name">
            <span className="ph-ring" style={{ borderColor: colors.failed }} />
            <span className="ph-sub-title">Build failed</span>
            <span className="ph-sub-id">{f.uuid.slice(0, 8)}</span>
            <span className="ph-sub-rel ph-reveal" style={{ color: '#e09a9a' }}>· {when} · not acknowledged · {short(f.commitID)} “{firstLine(f.commitMessage)}”</span>
        </div>
        {wide && <div className="ph-lane" style={{ opacity: faded ? 0.45 : 1 }}>
            <span className="tie" style={{ left: x + '%', bottom: 'calc(50% + 10px)', height: tieH, borderLeft: `1px dotted ${colors.failed}` }} />
            <span className="sha" style={{ left: x + '%', borderColor: colors.failed, color: colors.failed }}>{short(f.commitID)}</span>
        </div>}
        <div className="ph-right">
            <div className="ph-state">
                <span className="status" style={{ color: colors.failed }}>Failed</span>
                <span className="meta" style={{ color: '#a199a1' }}>{reason}</span>
            </div>
            <button className="ph-act --sub --failed" onClick={e => { e.stopPropagation(); p.onFailure(f); }} aria-label="See error"><span className="label">See error</span><IconAlertTriangle className="icon" /></button>
            <button className="ph-more" title="Failure options" onClick={e => {
                e.stopPropagation();
                p.onMenu({ kind: 'failure', uuid: f.uuid, rect: e.currentTarget.getBoundingClientRect() });
            }}><IconDots className="icon" /></button>
        </div>
    </div>;
};

/**
 * FailuresRow is the failures of a ref in one line, and what dismisses them together. It knows which
 * ones a later build fixed (a session of the ref runs at a commit made after theirs): when only some
 * are, it dismisses those and leaves the ones that still say something.
 */
const FailuresRow = (p: TRowProps & { row: Extract<TRow, { type: 'failures' }> }) => {
    const { row, wide } = p;
    const m = row.model, all = row.failures.length, fixed = row.fixed.length, by = row.by?.sha;
    const some = fixed > 0 && fixed < all;
    const target = some ? row.fixed : row.failures;
    const context = fixed === all ? `all before ${by}, which runs`
        : some ? `${fixed} before ${by}, which runs · ${all - fixed} after it`
        : by ? `all after ${by}, which still runs`
        : 'not acknowledged';
    const hint = some ? `Dismiss the ${fixed} failed builds before ${by}, which runs`
        : `Dismiss the ${all} failed builds of ${m.name}`;
    const faded = p.hover && p.hover !== m.name;
    return <div
        className="ph-grid ph-sub --summary"
        style={{ gridTemplateColumns: p.cols, height: 46 }}
        onMouseEnter={() => p.hover !== m.name && p.setHover(m.name)}
        onMouseLeave={() => p.setHover(null)}>
        <div className="ph-sub-name">
            <IconAlertTriangle className="ph-sub-icon" style={{ color: colors.failed }} />
            <span className="ph-sub-title">{all} builds failed</span>
            <span className="ph-sub-rel ph-reveal" style={{ color: '#e09a9a' }}>· {context}</span>
        </div>
        {wide && <div className="ph-lane" style={{ opacity: faded ? 0.45 : 1 }} />}
        <div className="ph-right">
            <div className="ph-state">
                <span className="status" style={{ color: fixed ? colors.running : colors.failed }}>{fixed === all ? 'Fixed' : some ? `${fixed} fixed` : 'Failed'}</span>
                <span className="meta" style={{ color: '#a199a1' }}>{fixed ? `by ${by}` : by ? `after ${by}` : 'no build runs'}</span>
            </div>
            <button className="ph-act --sub --dismiss" disabled={p.dismissing} title={`${hint}: they stay in the failures list`} aria-label={hint}
                onClick={e => { e.stopPropagation(); p.onDismiss(target); }}>
                <span className="label">{some ? `Dismiss ${fixed}` : 'Dismiss all'}</span>
                {p.dismissing ? <IconLoader2 className="icon ph-spin" /> : <IconX className="icon" />}
            </button>
            <span className="ph-spacer" />
        </div>
    </div>;
};

/** Overlay draws the branches leaving main (and merging back) across the rows */
const Overlay = ({ rows, laneW, focus, height }: { rows: TRow[]; laneW: number; focus: string | null; height: number }) => {
    const P = (x: number) => x / 100 * laneW;
    const R = 14;
    const yMain = rowHeight / 2;
    const under = ticks.map(h => <line key={'t' + h} x1={P(X(h))} x2={P(X(h))} y1={0} y2="100%" stroke="#211f24" strokeWidth={1} />);
    const paths: React.ReactNode[] = [];
    const lines: React.ReactNode[] = [];
    const trunks = new Map<number, true>();
    const opacity = (name: string) => !focus || focus === name ? 1 : 0.22;
    for (const row of rows) {
        if (row.type !== 'ref' || row.model.isMain) continue;
        const m = row.model, y = row.y, color = m.lane;
        if (m.stale) {
            lines.push(<path key={'s' + m.name} d={`M0 ${y}H${P(5)}`} stroke={color} strokeOpacity={0.45 * opacity(m.name)}
                strokeWidth={focus === m.name ? 2.5 : 1.25} strokeDasharray="2 4" fill="none" />);
            continue;
        }
        if (m.forkX == null) continue;
        const fx = P(m.forkX), ax = P(m.commits[0]?.x ?? m.head.x), ex = P(m.head.x);
        // Down from the fork, then a bend toward the branch's first commit, and into it: to its left
        // too, when its date is older than the fork's (a rebased or cherry-picked commit)
        const toward = ax < fx ? -1 : 1;
        const rr = Math.min(R, Math.abs(ax - fx));
        trunks.set(fx, true);
        let d = `M${fx} ${yMain}V${y - rr}` + (rr > 0.5 ? `Q${fx} ${y} ${fx + toward * rr} ${y}` : '') + `H${ax}`;
        if (m.mergeX != null) {
            const mx = P(m.mergeX), mv = mx - 5;
            const r2 = Math.max(0, Math.min(R, mv - Math.max(ex, ax)));
            d += `H${mv - r2}` + (r2 > 0.5 ? `Q${mv} ${y} ${mv} ${y - r2}` : '') + `V${yMain + 10}Q${mv} ${yMain + 3} ${mx} ${yMain}`;
        } else {
            d += `H${Math.max(ex, ax)}`;
        }
        const muted = m.ref.merged;
        paths.push(<path key={'b' + m.name} d={d} stroke={color} strokeOpacity={(muted ? 0.6 : 0.9) * opacity(m.name)}
            strokeWidth={focus === m.name ? 3 : 1.25} strokeDasharray={muted ? '4 4' : undefined} fill="none" strokeLinecap="round" strokeLinejoin="round" />);
        if (focus === m.name) lines.push(<path key={'fv' + m.name} d={`M${fx} ${yMain}V${y - rr}`} stroke={color} strokeWidth={3} fill="none" strokeLinecap="round" />);
    }
    return <svg className="ph-overlay" width={laneW} height={height} style={{ left: laneLeft }} aria-hidden="true">
        {under}
        {paths.reverse()}
        {lines}
        {Array.from(trunks.keys()).map(x => <circle key={'tj' + x} cx={x} cy={yMain} r={3} fill="#9a929c" />)}
    </svg>;
};
