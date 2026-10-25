import React, { useEffect, useMemo, useState } from 'react';
import { IGraph, IGraphCommit, ISession } from '@polo/common/state/types';
import {
    IconAlertTriangle, IconArrowRight, IconArrowsExchange, IconArrowUpRight, IconBox, IconChevronDown, IconChevronUp, IconClipboard,
    IconCode, IconFileText, IconGitBranch, IconGitCommit, IconGitCompare, IconGitFork, IconShare2, IconTag, IconTrash, IconX,
} from './icons';
import { colors, elapsed, firstLine, hoursAgo, IBoardSession, phaseLabels, rel, shortDate, short, timeLeft } from './model';
import { useBuildProgress } from './progress';
import { painted, spansOf } from '../build/ansi';

export type TSheet = {
    /** The branch (or tag) the commit was picked from, null for a commit on its own */
    ref   : string | null;
    hash  : string;
    /** A commit looked up in the history, on no ref */
    commit?: IGraphCommit;
};

type TProps = {
    sheet     : TSheet;
    graph     : IGraph;
    sessions  : IBoardSession[];
    failures  : ISession[];
    full      : boolean;
    builder   : boolean;
    primary   : React.RefObject<(() => void) | null>;
    onClose   : () => void;
    onSelect  : (ref: string | null, hash: string, commit?: IGraphCommit) => void;
    onEnter   : (s: IBoardSession) => void;
    onSwitch  : (s: IBoardSession) => void;
    onWatch   : (s: IBoardSession) => void;
    onLogs    : (uuid: string) => void;
    onJSON    : (uuid: string) => void;
    onKill    : (s: IBoardSession) => void;
    onCreate  : (checkout: string, label: string, hash: string) => void;
    onCopy    : (label: string, path: string) => void;
    onFailure : (f: ISession) => void;
};

export const Sheet = (p: TProps) => {
    const { sheet, graph, sessions } = p;
    const [share, setShare] = useState(false);
    const [armed, setArmed] = useState(false);
    useEffect(() => setArmed(false), [sheet.hash, sheet.ref]);

    const ref = sheet.ref ? graph.refs.find(r => r.name === sheet.ref) : undefined;
    const allCommits = useMemo(() => {
        const map = new Map<string, IGraphCommit>();
        for (const r of graph.refs) for (const c of r.commits) if (!map.has(c.hash)) map.set(c.hash, c);
        return map;
    }, [graph]);
    const session = sessions.find(s => s.hash === sheet.hash && (!ref || s.session.checkout === ref.name)) ?? sessions.find(s => s.hash === sheet.hash);
    const failure = p.failures.find(f => f.commitID === sheet.hash);
    const c: IGraphCommit = ref?.commits.find(x => x.hash === sheet.hash) ?? allCommits.get(sheet.hash) ?? sheet.commit
        ?? fromSession(session?.session ?? failure, sheet.hash);
    const tagNames = graph.refs.filter(r => r.kind === 'tag' && r.head === c.hash).map(r => r.name);
    const isTag = ref?.kind === 'tag';
    const kind = ref ? (isTag ? 'Tag' : 'Branch') : tagNames.length ? 'Tag' : 'Commit';
    const KindIcon = kind === 'Branch' ? IconGitBranch : kind === 'Tag' ? IconTag : IconGitCommit;
    const title = ref ? ref.name : tagNames[0] ?? short(c.hash);
    const onBranch = !ref && graph.refs.find(r => r.kind === 'branch' && r.commits.some(x => x.hash === c.hash));
    const now = Date.now();

    let sub: string;
    if (ref && !isTag) {
        const n = ref.commits.length;
        sub = ref.watched ? 'Watched · always running · hot-swaps on every push'
            : ref.main ? `The main branch · ${n} recent commit${n === 1 ? '' : 's'}`
            : ref.merged ? (ref.mergedAt ? `Merged into main at ${short(ref.mergedAt)}` : 'Merged into main')
            : `${n}${ref.more ? '+' : ''} commit${n === 1 ? '' : 's'} on top of ${graph.main || 'main'}`;
    } else if (ref || tagNames.length) {
        const tag = ref ?? graph.refs.find(r => r.name === tagNames[0])!;
        sub = `Tag${tag.merged ? ' on ' + (graph.main || 'main') : ''} · ${short(c.hash)}`;
    } else {
        sub = onBranch ? `On ${onBranch.name}` : 'Found in the history · not on any branch or tag head';
    }

    const list = ref && !isTag ? (ref.main ? ref.commits.slice(-6) : ref.commits).slice().reverse() : [c];
    const other = ref && !isTag && !session ? sessions.find(s => s.session.checkout === ref.name && s.hash !== c.hash && !s.alias) : undefined;
    const building = session?.state === 'building';
    const waiting = session?.state === 'waiting';
    const live = session && session.state !== 'building' && session.state !== 'waiting';
    const progress = useBuildProgress(session?.uuid, !!building);
    const headOfRef = ref && ref.head === c.hash;
    const checkout = headOfRef ? ref!.name : c.hash;
    const label = headOfRef ? ref!.name : short(c.hash);
    const canCreate = p.builder && !p.full;

    // Enter does what the sheet offers first
    p.primary.current = !session ? (canCreate ? () => p.onCreate(checkout, label, c.hash) : null)
        : live ? () => p.onEnter(session) : waiting && p.builder ? () => p.onSwitch(session) : null;

    const fork = ref && !isTag && !ref.main && ref.fork ? ref.fork : '';

    return <>
        <div className="ph-scrim" onClick={p.onClose} />
        <aside className="ph-sheet" data-screen-label="Build point sheet" role="dialog" aria-label={`${kind} ${title}`}>
            <div className="ph-sheet-head">
                <div className="text">
                    <span className="ph-sheet-kind"><KindIcon className="icon" />{kind}</span>
                    <span className="ph-sheet-title">{title}</span>
                    <span className="ph-sheet-sub">{sub}</span>
                </div>
                <button className="ph-close" onClick={p.onClose} aria-label="Close"><IconX className="icon" /></button>
            </div>

            <div className="ph-sheet-list" style={building ? { flex: '0 1 auto', minHeight: 64, maxHeight: '28%' } : { flex: '1 1 auto', minHeight: 200 }}>
                <span className="ph-eyebrow">Pick a commit</span>
                <div className="ph-commits">
                    {list.map(it => {
                        const s = sessions.find(x => x.hash === it.hash), f = p.failures.find(x => x.commitID === it.hash);
                        const selected = it.hash === c.hash;
                        const sessColor = s ? (s.state === 'building' ? colors.building : colors.running) : f ? colors.failed : '#8b828b';
                        const tag = s ? (s.state === 'building' ? 'building' : s.alias ? s.name : 'running') : f ? 'failed' : graph.refs.find(r => r.kind === 'tag' && r.head === it.hash)?.name ?? '';
                        return <button key={it.hash} className={`ph-commit ${selected ? '--sel' : ''}`} onClick={() => p.onSelect(sheet.ref, it.hash, sheet.commit)}>
                            <span className="node">
                                <i style={{ background: selected ? '#f2f0f2' : '#6b636e' }} />
                                {(s || f) && <b className={s?.state === 'building' ? '--building' : ''} style={{ borderColor: sessColor }} />}
                            </span>
                            <span className="stack">
                                <span className="msg" style={{ fontWeight: selected ? 600 : 500, color: selected ? '#f2f0f2' : '#bbb4bb' }}>{firstLine(it.message)}</span>
                                <span className="by"><span className="mono">{short(it.hash)}</span> · {it.author} · {rel(hoursAgo(it.committedAt || it.date, now))}</span>
                            </span>
                            <span className="tag" style={{ color: s || f ? sessColor : '#8b828b' }}>{tag}</span>
                        </button>;
                    })}
                </div>
                {fork && <button className="ph-fork" onClick={() => p.onSelect(graph.main, fork)}>
                    <IconGitFork className="icon" />Forked from {graph.main || 'main'} at {short(fork)}
                </button>}
            </div>

            <div className="ph-sheet-foot" style={building ? { flex: '1 0 auto' } : { flex: '0 1 auto', maxHeight: '62%' }}>
                <div className="ph-quote">
                    <span className="msg">{c.message.trim() || '(no message)'}</span>
                    <span className="by"><b>~ {c.author}</b>  ({c.authorEmail} · {shortDate(Date.parse(c.date))})</span>
                    <span className="hash">{c.hash}</span>
                </div>

                {live && <>
                    <div className="ph-line">
                        <span className="ph-running" style={session.state === 'degraded' ? { color: colors.failed } : undefined}>
                            <i style={session.state === 'degraded' ? { borderColor: colors.failed } : undefined} />
                            Session {session.id} {session.state === 'degraded' ? 'is failing its health check' : session.state === 'stopping' ? 'is stopping' : 'is running'}
                        </span>
                        <span className="mono" style={{ fontSize: 12, color: session.secs != null && session.secs < 300 ? colors.failed : '#a199a1' }}>{timeLeft(session.secs)}</span>
                    </div>
                    <button className="ph-share-btn" onClick={() => setShare(!share)}>
                        <IconShare2 className="icon" />Share links{share ? <IconChevronUp size={14} /> : <IconChevronDown size={14} />}
                    </button>
                    {share && <div className="ph-links">
                        {[
                            ...(session.session.smartURL && !session.alias ? [{ label: 'Link', path: session.session.smartURL }] : []),
                            { label: 'Permalink', path: session.session.permalink },
                            { label: 'Forward', path: session.session.forwardLink },
                        ].map(l => <button key={l.label} className="ph-link" onClick={() => p.onCopy(l.label, l.path)}>
                            <span className="label">{l.label}</span>
                            <span className="path">{l.path}</span>
                            <IconClipboard className="icon" />
                        </button>)}
                    </div>}
                    <button className="ph-primary" onClick={() => p.onEnter(session)}>Open app <IconArrowUpRight className="icon" /></button>
                    <div className="ph-tools">
                        <button className="ph-tool" onClick={() => p.onLogs(session.uuid)}><IconFileText className="icon" />Build logs</button>
                        <button className="ph-tool" onClick={() => p.onJSON(session.uuid)}><IconCode className="icon" />JSON API</button>
                        {p.builder && <button className={`ph-tool --danger ${armed ? '--armed' : ''}`} onClick={() => {
                            if (!armed) return setArmed(true);
                            setArmed(false);
                            p.onKill(session);
                        }}><IconTrash className="icon" />{armed ? 'Click again to delete' : 'Delete'}</button>}
                    </div>
                </>}

                {waiting && <>
                    <div className="ph-line">
                        <span className="ph-running" style={{ color: colors.waiting }}>
                            <i style={{ borderColor: colors.waiting }} />
                            Session {session.id} is built and waits for a switch
                        </span>
                    </div>
                    {p.builder && <button className="ph-primary" onClick={() => p.onSwitch(session)}>Switch now <IconArrowsExchange className="icon" /></button>}
                    <div className="ph-tools">
                        <button className="ph-tool" onClick={() => p.onLogs(session.uuid)}><IconFileText className="icon" />Build logs</button>
                        <button className="ph-tool" onClick={() => p.onJSON(session.uuid)}><IconCode className="icon" />JSON API</button>
                        {p.builder && <button className={`ph-tool --danger ${armed ? '--armed' : ''}`} onClick={() => {
                            if (!armed) return setArmed(true);
                            setArmed(false);
                            p.onKill(session);
                        }}><IconTrash className="icon" />{armed ? 'Click again to delete' : 'Delete'}</button>}
                    </div>
                    <span className="ph-note">{p.builder ? 'Switching stops the running session, then starts this one.' : 'A builder switches to it: the running session serves until then.'}</span>
                </>}

                {building && <>
                    <div className="ph-progress">
                        <div className="head">
                            <span><i />{session.replaces ? `Replacement · ${progress.phase.label}` : progress.phase.label}</span>
                            <span className="mono">{elapsed(session.elapsed)} elapsed</span>
                        </div>
                        <div className="ph-steps">
                            {phaseLabels.map((name, i) => {
                                const step = progress.phase.step;
                                const text = i === 2 && step === 2 ? progress.phase.label.replace('Health check', 'Health') : name;
                                return <div key={name}>
                                    <span style={{ background: i < step ? '#9b3c41' : i === step ? '#dcd7dc' : '#36323a' }} />
                                    <b style={{ color: i <= step ? '#dcd7dc' : '#756c75' }}>{text}</b>
                                </div>;
                            })}
                        </div>
                    </div>
                    <LogTail logs={progress.logs} />
                    <button className="ph-secondary" onClick={() => p.onWatch(session)}>Open build page <IconArrowRight className="icon" /></button>
                    <span className="ph-note">You'll be taken into the app as soon as it passes its health check.</span>
                </>}

                {!session && <>
                    {failure && <button className="ph-notice --fail" onClick={() => p.onFailure(failure)}>
                        <IconAlertTriangle className="icon" style={{ color: colors.failed }} />
                        <span className="grow">The last build of this commit failed {rel(hoursAgo(failure.createdAt, now))}.</span>
                        <span className="go" style={{ color: '#e09a9a' }}>View failure</span>
                    </button>}
                    {other && <button className="ph-notice" onClick={() => p.onSelect(sheet.ref, other.hash)}>
                        <IconGitCompare className="icon" style={{ color: colors.running }} />
                        <span className="grow">{ref!.name} already runs at {other.sha}. Creating here starts a second session.</span>
                        <span className="go" style={{ color: colors.running }}>Go to it</span>
                    </button>}
                    <button className="ph-primary" disabled={!canCreate} onClick={() => p.onCreate(checkout, label, c.hash)}>
                        Create session <IconBox className="icon" />
                    </button>
                    <span className={`ph-note ${p.full && p.builder ? '--warn' : ''}`}>
                        {!p.builder ? 'Only builders can create sessions.'
                            : p.full ? 'Reached maximum concurrent sessions for this application.'
                            : `Checks out ${short(c.hash)}, builds and health-checks it`}
                    </span>
                </>}
            </div>
        </aside>
    </>;
};

/** LogTail is the end of the build log, the way a person reads it: commands, Polo's steps, output */
const LogTail = ({ logs }: { logs: { uuid: string; type: string; message: string }[] }) =>
    <div className="ph-tail">
        {logs.slice(-40).map(log => {
            const spans = spansOf(log.message);
            const text = spans ? spans.map(s => s.text).join('') : log.message;
            if (log.type === 'stdin') return <div key={log.uuid} className="--cmd" title="Command (stdin)"><span className="prefix">$</span><span className="text">{text}</span></div>;
            if (log.type === 'stdout' || log.type === 'stderr') {
                return <div key={log.uuid} className={`--out ${log.type === 'stderr' ? '--err' : ''}`} title={`Output (${log.type})`}><span className="prefix" /><span className="text">{spans ? painted(spans) : text}</span></div>;
            }
            const bad = /fail|error|abort/i.test(text) || log.type === 'error' || log.type === 'critical';
            const good = /passed|available|started/i.test(text);
            return <div key={log.uuid} className="--polo" title="Polo">
                <span className="prefix" style={{ color: bad ? colors.failed : good ? colors.running : '#6b636e' }}>●</span>
                <span className="text" style={{ color: bad ? '#f2a39a' : good ? '#b2e0bc' : '#bbb4bb' }}>{text}</span>
            </div>;
        })}
    </div>;

function fromSession(session: ISession | undefined, hash: string): IGraphCommit {
    return {
        hash, message: session?.commitMessage ?? '', author: session?.commitAuthorName ?? '', authorEmail: session?.commitAuthorEmail ?? '',
        date: session?.commitDate ?? new Date().toISOString(), committedAt: session?.commitDate ?? new Date().toISOString(), merge: false,
    };
}
