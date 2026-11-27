import { IGraph, IGraphCommit, IGraphRef, ISession, SessionStatus } from '@polo/common/state/types';

// The board is a time axis over the last seven days, denser near "now" (a square root scale)
export const weekHours = 168;
export const X = (hours: number) => 2 + (1 - Math.sqrt(Math.min(Math.max(hours, 0), weekHours) / weekHours)) * 95;
export const ticks = [144, 72, 24, 6, 1, 0];

export const rowHeight = 72;
export const sectionHeight = 36;
export const subHeight = 46;
export const replacementHeight = 40;
// Lane geometry: 16px padding, a 300px name column and a 250px session column, 20px gaps
export const laneLeft = 336;
export const laneChrome = 622;
export const narrowBoard = 1040;

export const colors = {
    main: '#dcd7dc',
    tag: '#bbb4bb',
    running: '#8fc79c',
    building: '#dcd7dc',
    // Built, waiting for a builder to switch to it (recycle.replace: confirm)
    waiting: '#a8a0ff',
    failed: '#e07a6c',
    lanes: ['#a796c4', '#7fb5bf', '#9fb58a', '#8fa3c9', '#c79bb4', '#b9a98a'],
};

export const hoursAgo = (iso: string, now: number) => (now - Date.parse(iso)) / 3600e3;
export const short = (hash: string) => hash.slice(0, 7);
export const firstLine = (message: string) => (message ?? '').split('\n')[0];

export function rel(hours: number) {
    if (hours < 1) return `${Math.max(1, Math.round(hours * 60))}m ago`;
    if (hours < 24) return `${Math.round(hours)}h ago`;
    return `${Math.round(hours / 24)}d ago`;
}

export function relSeconds(seconds: number) {
    if (seconds < 60) return `${Math.max(0, Math.round(seconds))}s ago`;
    return rel(seconds / 3600);
}

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const pad = (n: number) => String(n).padStart(2, '0');
export function shortDate(time: number) {
    const d = new Date(time);
    return `${pad(d.getDate())} ${months[d.getMonth()]} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}
export const tickLabel = (hours: number, now: number) =>
    hours === 0 ? 'now' : hours < 24 ? `${hours}h` : shortDate(now - hours * 3600e3).slice(0, 6);

export function timeLeft(seconds: number | null) {
    if (seconds == null) return 'always on';
    const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60), s = seconds % 60;
    return (h ? `${h}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`) + ' left';
}

export function elapsed(seconds: number) {
    const s = Math.max(0, Math.floor(seconds));
    return `${Math.floor(s / 60)}:${pad(s % 60)}`;
}

export const initials = (name: string) =>
    name.split(/\s+/).filter(Boolean).map(w => w[0]).join('').slice(0, 2).toUpperCase() || '?';

/** A session as the board shows it */
export interface IBoardSession {
    session : ISession;
    uuid    : string;
    id      : string;
    sha     : string;
    hash    : string;
    name    : string;
    /** Built from a bare commit: its name is an alias */
    alias   : boolean;
    /** waiting: built, it waits for a builder to switch to it (recycle.replace: confirm) */
    state   : 'running' | 'building' | 'waiting' | 'degraded' | 'stopping';
    /** Seconds left, null when it never expires */
    secs    : number | null;
    /** Seconds since it was requested */
    elapsed : number;
    /** The alive session it will replace (hot swap) */
    replaces?: string;
    /** When its commit was made, in hours */
    hours   : number;
}

export function boardSession(session: ISession, all: ISession[], now: number, receivedAt: number): IBoardSession {
    const state = session.awaitingConfirmation ? 'waiting'
        : session.status === SessionStatus.STARTING ? 'building'
        : session.status === SessionStatus.DEGRADED ? 'degraded'
        : session.status === SessionStatus.STOPPING ? 'stopping'
        : 'running';
    // Sessions of watched branches never expire (age -1)
    const secs = state !== 'running' || session.age < 0 ? null : Math.max(0, Math.round(session.age - (now - receivedAt) / 1000));
    const replaces = session.replacesSessions?.find(uuid => all.some(s => s.uuid === uuid));
    return {
        session, uuid: session.uuid, id: session.uuid.slice(0, 8), sha: short(session.commitID), hash: session.commitID,
        name: session.displayName, alias: session.displayName === session.alias && session.checkout !== session.displayName,
        state, secs, elapsed: (now - Date.parse(session.createdAt)) / 1000, replaces,
        hours: hoursAgo(session.commitDate, now),
    };
}

/** How far a build went, from its log */
export interface IPhase {
    step : 0 | 1 | 2 | 3;
    label: string;
    short: string;
}

export const phaseLabels = ['Checkout', 'Build', 'Health check', 'Ready'];

export function phaseOf(logs: { type: string; message: string }[], metrics: string[], status?: SessionStatus): IPhase {
    if (status === SessionStatus.STARTED) return { step: 3, label: 'Ready', short: 'ready' };
    let health: RegExpMatchArray | null = null;
    let commands = false;
    for (const log of logs) {
        if (log.type === 'stdin') commands = true;
        const m = log.message.match(/^\[(\d+)\/(\d+)\] Session healthcheck failed/);
        if (m) health = m;
        if (log.message === 'Session available') return { step: 3, label: 'Ready', short: 'ready' };
    }
    if (health) {
        const max = Number(health[2]), n = Math.min(max, Number(health[1]) + 1);
        return { step: 2, label: `Health check ${n}/${max}`, short: `health ${n}/${max}` };
    }
    if (metrics.includes('Startup commands') || metrics.includes('Build (total)')) {
        return { step: 2, label: 'Health check', short: 'health' };
    }
    if (commands) return { step: 1, label: 'Building', short: 'building' };
    return { step: 0, label: 'Checking out', short: 'checkout' };
}

export interface IBoardCommit extends IGraphCommit {
    hours: number;
    x    : number;
}

/** A branch or a tag with what runs on it */
export interface IRefModel {
    ref     : IGraphRef;
    name    : string;
    isMain  : boolean;
    isTag   : boolean;
    lane    : string;
    commits : IBoardCommit[];
    head    : IBoardCommit;
    stale   : boolean;
    /** Where the branch leaves main and joins it back, in % of the lane */
    forkX   : number | null;
    forkHash: string;
    mergeX  : number | null;
    sessions: IBoardSession[];
    failures: ISession[];
    live    : boolean;
}

export interface IAssignInput {
    graph   : IGraph;
    sessions: IBoardSession[];
    failures: ISession[];
    view    : 'Branches' | 'Tags';
    now     : number;
}

export function laneColor(ref: IGraphRef, branchIndex: number) {
    if (ref.main) return colors.main;
    if (ref.kind === 'tag') return colors.tag;
    return colors.lanes[branchIndex % colors.lanes.length];
}

const rank = (name: string) => name.startsWith('hotfix') ? 1 : /^dev/.test(name) ? 2 : name.startsWith('feature') ? 3 : 4;

/** The branches in the order of the board: main, hotfix/, dev, feature/, the others */
export const sortedBranches = (graph: IGraph) => graph.refs.filter(r => r.kind === 'branch')
    .sort((a, b) => Number(b.main) - Number(a.main) || rank(a.name) - rank(b.name) || a.name.localeCompare(b.name));

/** laneOf is the color of a ref on the board, so other pages can use the same */
export function laneOf(graph: IGraph, name: string) {
    const ref = graph.refs.find(r => r.name === name);
    if (!ref) return colors.main;
    return laneColor(ref, sortedBranches(graph).filter(r => !r.main).indexOf(ref));
}

/** refModels places the commits in time and gives each session (and failure) to one ref */
export function refModels({ graph, sessions, failures, view, now }: IAssignInput): IRefModel[] {
    const commit = (c: IGraphCommit): IBoardCommit => {
        const hours = hoursAgo(c.committedAt || c.date, now);
        return { ...c, hours, x: X(hours) };
    };
    const branches = sortedBranches(graph);
    const tags = graph.refs.filter(r => r.kind === 'tag');
    const refs = view === 'Tags' ? tags : branches;
    const main = branches.find(r => r.main);
    const mainCommits = (main?.commits ?? []).map(commit);
    const nonMain = branches.filter(r => !r.main);

    const models = refs.map(ref => {
        const commits = ref.commits.map(commit);
        const head = commits[commits.length - 1] ?? commit({ hash: ref.head, message: '', author: '', authorEmail: '', date: new Date(now).toISOString(), committedAt: new Date(now).toISOString(), merge: false });
        let forkX: number | null = null;
        if (ref.fork && !ref.main) {
            const at = mainCommits.find(c => c.hash === ref.fork);
            // A fork older than the commits main lists is on main's dashed past, and never after the
            // branch's own first commit (the line would reach the row beside it)
            forkX = at ? at.x : Math.min(mainCommits.length ? mainCommits[0].x : X(weekHours), commits[0]?.x ?? Infinity);
        }
        const merge = ref.mergedAt ? mainCommits.find(c => c.hash === ref.mergedAt) : undefined;
        const model: IRefModel = {
            ref, name: ref.name, isMain: ref.main, isTag: ref.kind === 'tag',
            lane: laneColor(ref, nonMain.indexOf(ref)),
            commits, head, stale: !ref.main && ref.kind === 'branch' && head.hours > weekHours,
            forkX, forkHash: ref.fork, mergeX: merge ? merge.x : null,
            sessions: [], failures: [], live: false,
        };
        return model;
    });

    const byName = new Map(models.map(m => [m.name, m]));
    const byCommit = new Map<string, IRefModel[]>();
    for (const m of models) {
        for (const c of m.ref.commits) (byCommit.get(c.hash) ?? byCommit.set(c.hash, []).get(c.hash)!).push(m);
    }
    const mainModel = models.find(m => m.isMain);
    const owner = (checkout: string, hash: string): IRefModel | undefined => {
        const named = byName.get(checkout);
        if (named && (named.ref.head === hash || named.ref.commits.some(c => c.hash === hash))) return named;
        if (view === 'Tags') return models.find(m => m.ref.head === hash);
        const holders = byCommit.get(hash) ?? [];
        return holders.find(m => m.isMain) ?? holders[0] ?? mainModel;
    };
    for (const s of sessions) owner(s.session.checkout, s.hash)?.sessions.push(s);
    for (const f of failures) {
        if (sessions.some(s => s.hash === f.commitID)) continue;
        owner(f.checkout, f.commitID)?.failures.push(f);
    }
    for (const m of models) {
        m.sessions.sort((a, b) => b.hours - a.hours);
        m.live = m.sessions.length > 0;
    }
    return models;
}

export const prefixOf = (name: string) => name.includes('/') ? name.split('/')[0] : 'other';

// The rows of the board, in order, with the vertical center of each (for the lines)
export type TRow =
    | { type: 'section'; key: string; label: string; count: number; dot: string; older?: boolean; y: number }
    | { type: 'ref'; key: string; model: IRefModel; sticky?: boolean; y: number }
    | { type: 'session'; key: string; model: IRefModel; session: IBoardSession; replacement: boolean; y: number; parentY: number }
    | { type: 'failure'; key: string; model: IRefModel; failure: ISession; y: number; parentY: number }
    /** The failures of a ref as one line, above them: what dismisses them together */
    | { type: 'failures'; key: string; model: IRefModel; failures: ISession[]; fixed: ISession[]; by?: IBoardSession; y: number; parentY: number };

/**
 * fixedFailures are the failures of a ref that a later build made history: a session of the ref
 * runs at a commit made after theirs. by is that session (the one of the latest commit).
 */
export function fixedFailures(model: IRefModel): { fixed: ISession[]; by?: IBoardSession } {
    const by = model.sessions.filter(s => s.state === 'running' && !s.alias).sort((a, b) => a.hours - b.hours)[0];
    if (!by) return { fixed: [] };
    const builtAt = Date.parse(by.session.commitDate);
    return { fixed: model.failures.filter(f => Date.parse(f.commitDate) < builtAt), by };
}

export interface IRowsInput {
    models  : IRefModel[];
    view    : 'Branches' | 'Tags';
    liveOnly: boolean;
    prefix  : string | null;
    showOld : boolean;
    /** Whoever looks may dismiss the failures: a ref with several gets a line that does it for all */
    dismissable?: boolean;
}

export function boardRows({ models, view, liveOnly, prefix, showOld, dismissable }: IRowsInput) {
    const rows: TRow[] = [];
    let y = 0;
    const push = (row: TRow, height: number) => {
        row.y = y + height / 2;
        y += height;
        rows.push(row);
    };
    const put = (model: IRefModel, sticky = false) => {
        const parent: TRow = { type: 'ref', key: 'ref:' + model.name, model, sticky, y: 0 };
        push(parent, rowHeight);
        for (const s of model.sessions.filter(s => !s.replaces)) {
            push({ type: 'session', key: 's:' + s.uuid, model, session: s, replacement: false, y: 0, parentY: parent.y }, subHeight);
            const replacement = model.sessions.find(r => r.replaces === s.uuid);
            if (replacement) push({ type: 'session', key: 's:' + replacement.uuid, model, session: replacement, replacement: true, y: 0, parentY: parent.y }, replacementHeight);
        }
        // A replacement whose session belongs to another ref
        for (const s of model.sessions.filter(s => s.replaces && !model.sessions.some(o => o.uuid === s.replaces))) {
            push({ type: 'session', key: 's:' + s.uuid, model, session: s, replacement: true, y: 0, parentY: parent.y }, replacementHeight);
        }
        if (dismissable && model.failures.length > 1) {
            push({ type: 'failures', key: 'fs:' + model.name, model, failures: model.failures, ...fixedFailures(model), y: 0, parentY: parent.y }, subHeight);
        }
        for (const f of model.failures) push({ type: 'failure', key: 'f:' + f.uuid, model, failure: f, y: 0, parentY: parent.y }, subHeight);
    };
    const section = (label: string, count: number, dot: string, older = false) =>
        push({ type: 'section', key: 'sec:' + label, label, count, dot, older, y: 0 }, sectionHeight);
    const recent = (a: IRefModel, b: IRefModel) => a.head.hours - b.head.hours;
    const live = (m: IRefModel) => m.live || m.failures.length > 0;

    let liveRows: number;
    if (view === 'Tags') {
        const tags = [...models].sort(recent);
        liveRows = tags.filter(live).length;
        (liveOnly ? tags.filter(live) : tags).forEach(m => put(m));
    } else {
        const main = models.find(m => m.isMain);
        const others = models.filter(m => !m.isMain && (!prefix || prefixOf(m.name) === prefix));
        const liveRefs = others.filter(live).sort(recent);
        const active = others.filter(m => !live(m) && !m.stale).sort(recent);
        const old = others.filter(m => !live(m) && m.stale).sort(recent);
        liveRows = models.filter(m => !m.isMain && live(m)).length + (main ? 1 : 0);
        if (main) put(main, true);
        if (liveRefs.length) {
            section('Live', liveRefs.length, colors.running);
            liveRefs.forEach(m => put(m));
        }
        if (!liveOnly) {
            if (active.length) {
                section('Active this week', active.length, '#8b828b');
                active.forEach(m => put(m));
            }
            if (old.length) {
                section('Older', old.length, '#5c5560', true);
                if (showOld) old.forEach(m => put(m));
            }
        }
    }
    return { rows, height: y, liveRows };
}

/** The six most used prefixes of the branch names, after "all" */
export function prefixes(graph: IGraph) {
    const counts: Record<string, number> = {};
    const branches = graph.refs.filter(r => r.kind === 'branch' && !r.main);
    for (const r of branches) counts[prefixOf(r.name)] = (counts[prefixOf(r.name)] ?? 0) + 1;
    return [['all', branches.length] as [string, number], ...Object.entries(counts).sort((a, b) => b[1] - a[1]).slice(0, 6)];
}
