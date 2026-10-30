import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { APIRequestResult, unwrap } from '@polo/common/api/common';
import { retrieveSessionHealthcheckAPI } from '@polo/common/api/session';
import { useClipboard } from '@polo/common/components/hooks/use-clipboard';
import { can, isUnauthorized, useMe, useVisitor } from '@polo/common/state/me';
import {
    useAcknowledgeFailure, useFailedSession, useFailedSessionLogs, useGraph, useSession, useSessionActions, useSessionLogs,
} from '@polo/common/state/queries';
import { ISession, ISessionLog, SessionStatus } from '@polo/common/state/types';
import { managerConfiguration } from '@polo/common/utils/configuration';
import {
    IconAlertTriangle, IconArrowLeft, IconArrowUpRight, IconArrowsExchange, IconBox, IconCheck, IconChevronRight, IconClipboard, IconCode,
    IconExternalLink, IconFileText, IconGitBranch, IconGitCommit, IconLink, IconLogout, IconPlayerPause, IconTag, IconTrash,
    PoloMark, TIcon,
} from '../home/icons';
import { initials } from '../home/model';
import { BuildLog } from './build-log';
import { CommitStrip, placeOf } from './commit-strip';
import { clock, IBuildProgress, progressOf, seconds } from './log-model';
import '../home/home.css';
import './build.css';

// xterm is only loaded with advanced_terminal_output
const SessionTerminal = React.lazy(() => import('./terminal').then(m => ({ default: m.SessionTerminal })));

type TState = 'building' | 'waiting' | 'degraded' | 'ready' | 'failed' | 'cancelled' | 'stopped' | 'missing';

// Seconds before a session that just got ready opens
const countdownFrom = 5;

/** BuildPage follows a session from its request to the app: /_polo_/session/<uuid>/<path>, or .../logs to only read */
export const BuildPage = () => {
    const params = useParams();
    const uuid = params.uuid ?? '';
    const catchall = params['*'] ?? '';
    const logsOnly = catchall === 'logs' || catchall.startsWith('logs/');
    // Where the app opens: the path asked for (after logs/ in the logs view)
    const returnPath = logsOnly ? catchall.slice(5) : catchall;

    const actions = useSessionActions();
    const { visitor } = useVisitor();
    const [cancelled, setCancelled] = useState(false);
    // Visitors (global.auth, public_sessions) may read the logs until the session started
    const live = useSessionLogs(uuid, !cancelled, visitor && !logsOnly);
    const building = live.status === SessionStatus.STARTING || live.status === SessionStatus.DEGRADED || live.status == null;
    const { data: session, error: sessionError } = useSession(uuid, building ? 2000 : false);
    // A visitor who may not follow this session (any more) goes to the app: Polo decides there
    const shut = live.unauthorized || isUnauthorized(sessionError);
    useEffect(() => {
        if (shut) location.replace(`/${returnPath}${location.search}`);
    }, [shut]);
    const gone = !shut && (live.failed || (!!sessionError && !session));
    const { data: failed, isError: notFailed } = useFailedSession(uuid, gone);
    const { data: failedLogs } = useFailedSessionLogs(uuid, !!failed);

    // What was seen of it, for when it goes away
    const seen = useRef<{ alive: boolean; ready: boolean; initial: SessionStatus | null }>({ alive: false, ready: false, initial: null });
    if (live.status && !gone) {
        seen.current.alive = true;
        seen.current.initial ??= live.status;
        if (live.status === SessionStatus.STARTED) seen.current.ready = true;
    }

    let state: TState;
    if (failed) state = 'failed';
    else if (cancelled) state = 'cancelled';
    else if (gone) state = notFailed ? (seen.current.ready ? 'stopped' : seen.current.alive ? 'cancelled' : 'missing') : 'building';
    else if (live.status === SessionStatus.STARTED) state = 'ready';
    else if (live.status === SessionStatus.DEGRADED) state = 'degraded';
    else if (live.status === SessionStatus.STOPPING) state = 'stopped';
    // Built: it waits for a builder to switch to it (recycle.replace: confirm)
    else if (session?.awaitingConfirmation) state = 'waiting';
    else state = 'building';

    const logs = failed ? (failedLogs ?? live.logs) : live.logs;
    const shown = failed ?? session;

    // Ready: open the app, after a countdown when the build was watched here
    const [countdown, setCountdown] = useState<number | null>(null);
    const [stayed, setStayed] = useState(false);
    const [redirecting, setRedirecting] = useState(false);
    const open = async () => {
        setRedirecting(true);
        const result = await actions.track(uuid);
        if (result.result === APIRequestResult.SUCCEEDED) location.href = `/${returnPath}${location.search}`;
        else setRedirecting(false);
    };
    useEffect(() => {
        if (state !== 'ready' || logsOnly || redirecting) return;
        // Visitors have nothing to stay for: the log stops with the start
        if (seen.current.initial === SessionStatus.STARTED || visitor) {
            open();
            return;
        }
        if (countdown == null && !stayed) setCountdown(countdownFrom);
    }, [state]);
    useEffect(() => {
        if (countdown == null || stayed || redirecting) return;
        if (countdown <= 0) {
            open();
            return;
        }
        const timeout = setTimeout(() => setCountdown(countdown - 1), 1000);
        return () => clearTimeout(timeout);
    }, [countdown, stayed, redirecting]);

    const cancel = async () => {
        setCancelled(true);
        await actions.kill(uuid);
    };
    // The session waiting to be switched to: it stops the running one, then starts
    const [switching, setSwitching] = useState(false);
    const confirm = async () => {
        setSwitching(true);
        const result = await actions.confirm(uuid);
        if (result.result !== APIRequestResult.SUCCEEDED) setSwitching(false);
    };
    useEffect(() => {
        if (state !== 'waiting') setSwitching(false);
    }, [state]);

    return <BuildView
        uuid={uuid}
        session={shown}
        logs={logs}
        state={state}
        logsOnly={logsOnly}
        failurePage={false}
        returnPath={returnPath}
        countdown={stayed ? null : countdown}
        stayed={stayed}
        redirecting={redirecting}
        onStay={() => setStayed(true)}
        onOpen={open}
        onCancel={cancel}
        switching={switching}
        onConfirm={confirm} />;
};

/** FailurePage is the build page of a session that failed: /_polo_/session/failing/<uuid>. Opening it acknowledges the failure. */
export const FailurePage = () => {
    const { uuid = '' } = useParams();
    const { visitor, known } = useVisitor();
    const { data: session, isError, error } = useFailedSession(uuid);
    const { data: logs } = useFailedSessionLogs(uuid);
    const { mutate: acknowledge } = useAcknowledgeFailure();
    // Visitors read the failure; acknowledging it is for those who manage Polo
    useEffect(() => {
        if (known && !visitor) acknowledge(uuid);
    }, [uuid, known, visitor]);
    useEffect(() => {
        if (isUnauthorized(error)) location.replace('/');
    }, [error]);
    return <BuildView
        uuid={uuid}
        session={session}
        logs={logs ?? []}
        state={isError ? 'missing' : 'failed'}
        logsOnly={false}
        failurePage
        returnPath=""
        countdown={null}
        stayed={false}
        redirecting={false} />;
};

type TViewProps = {
    uuid       : string;
    session    : ISession | undefined;
    logs       : ISessionLog[];
    state      : TState;
    logsOnly   : boolean;
    failurePage: boolean;
    returnPath : string;
    countdown  : number | null;
    stayed     : boolean;
    redirecting: boolean;
    onStay?    : () => void;
    onOpen?    : () => void;
    onCancel?  : () => void;
    switching? : boolean;
    onConfirm? : () => void;
};

type TButton = { label: string; icon: TIcon; kind: 'open' | 'err' | 'ghost'; run: () => void };

const ring = {
    building : { color: '#dcd7dc', style: 'dashed' as const, spin: true },
    waiting  : { color: '#a8a0ff', style: 'solid' as const, spin: false },
    degraded : { color: '#e07a6c', style: 'dashed' as const, spin: true },
    ready    : { color: '#8fc79c', style: 'solid' as const, spin: false },
    failed   : { color: '#e07a6c', style: 'solid' as const, spin: false },
    cancelled: { color: '#6b636e', style: 'solid' as const, spin: false },
    stopped  : { color: '#6b636e', style: 'solid' as const, spin: false },
    missing  : { color: '#6b636e', style: 'solid' as const, spin: false },
};

const BuildView = (p: TViewProps) => {
    const navigate = useNavigate();
    const copy = useClipboard();
    const actions = useSessionActions();
    const { data: me } = useMe();
    const { visitor, known } = useVisitor();
    const builder = !visitor && can(me, p.session?.applicationName, 'build');
    const { session, state, logs } = p;
    // The history of the branches is for those who manage Polo
    const { data: graph } = useGraph(known && !visitor ? session?.applicationName : undefined);
    const { data: healthcheck } = useQuery({
        queryKey: ['session', p.uuid, 'healthcheck'],
        queryFn: () => unwrap(retrieveSessionHealthcheckAPI(p.uuid)),
        enabled: !!p.uuid && state !== 'missing',
        staleTime: Infinity,
        retry: false,
    });
    const [now, setNow] = useState(() => Date.now());
    const active = state === 'building' || state === 'degraded';
    useEffect(() => {
        if (!active) return;
        const interval = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(interval);
    }, [active]);
    const [copied, setCopied] = useState<string | null>(null);
    useEffect(() => {
        if (!copied) return;
        const timeout = setTimeout(() => setCopied(null), 1600);
        return () => clearTimeout(timeout);
    }, [copied]);
    const [armed, setArmed] = useState(false);

    const createdAt = session ? Date.parse(session.createdAt) : now;
    const progress = useMemo(() => progressOf(logs, session?.metrics ?? [], session?.status, createdAt), [logs, session, createdAt]);
    const place = placeOf(graph, session?.checkout ?? '', session?.commitID ?? '');
    const name = session?.displayName ?? '';
    const max = healthcheck?.maxRetries ?? 0;
    const path = '/' + p.returnPath + location.search;
    const end = active ? now : (progress.readyAt ?? progress.lastAt ?? now);

    const goHome = () => navigate('/_polo_/');
    const seeError = () => navigate(`/_polo_/session/failing/${p.uuid}`);
    const retry = async () => {
        if (!session) return;
        const result = await actions.create(session.applicationName, session.checkout);
        if (result.result === APIRequestResult.SUCCEEDED) navigate(`/_polo_/session/${result.payload.uuid}/`);
    };

    const button = (label: string, icon: TIcon, kind: TButton['kind'], run: () => void): TButton => ({ label, icon, kind, run });
    const attempt = Math.min(max || Infinity, progress.failures + 1);
    let banner: { title: string; sub: string; tone: 'neutral' | 'ok' | 'bad' | 'off'; actions: TButton[] };
    switch (state) {
        case 'building': {
            const titles = ['Checking out the commit', 'Running the commands', max ? `Health check · attempt ${attempt} of ${max}` : 'Health check', 'Ready'];
            banner = { title: titles[progress.phase], sub: p.logsOnly ? 'Following the build log' : 'You’ll be taken into the app as soon as it answers', tone: 'neutral', actions: [] };
            break;
        }
        case 'waiting':
            banner = {
                title: p.switching ? 'Switching…' : 'Built · waiting for a switch',
                sub: p.switching ? 'The running session stops, then this one starts'
                    : builder ? 'The running session serves until you switch: it stops, then this one starts' : 'The running session serves until a builder switches to this one',
                tone: 'neutral',
                actions: builder && !p.switching ? [
                    button('All sessions', IconArrowLeft, 'ghost', goHome),
                    button('Switch now', IconArrowsExchange, 'open', () => p.onConfirm?.()),
                ] : [],
            };
            break;
        case 'degraded':
            banner = {
                title: max ? `Health check failing · attempt ${attempt} of ${max}` : 'Health check failing',
                sub: 'The session stopped answering: Polo retries, then stops it', tone: 'bad', actions: [],
            };
            break;
        case 'ready': {
            const passed = healthcheck && !healthcheck.enabled ? 'The commands finished'
                : progress.failures ? `Health check passed after ${progress.failures} retr${progress.failures === 1 ? 'y' : 'ies'}` : 'Health check passed';
            banner = {
                title: p.redirecting ? 'Taking you to the app…' : 'Ready',
                sub: p.logsOnly ? passed : p.stayed ? 'You chose to stay on the log' : p.countdown != null ? `Opening ${path} in ${p.countdown}s` : passed,
                tone: 'ok',
                actions: p.redirecting ? [] : [
                    ...(p.countdown != null && !p.stayed ? [button('Stay here', IconPlayerPause, 'ghost', () => p.onStay?.())] : []),
                    button('Open app', IconArrowUpRight, 'open', () => p.onOpen?.()),
                ],
            };
            break;
        }
        case 'failed': {
            const reason = session?.killReason;
            banner = {
                title: reason === 'healthcheck_failed' ? 'Health check never passed' : reason === 'build_failed' ? 'The build failed' : 'The session failed',
                sub: reason === 'healthcheck_failed' ? `${progress.failures || max} attempt${(progress.failures || max) === 1 ? '' : 's'}, the session was stopped`
                    : reason === 'build_failed' ? 'A step of the build failed, the session was stopped' : 'It stopped before it was ready',
                tone: 'bad',
                actions: [
                    button('All sessions', IconArrowLeft, 'ghost', goHome),
                    ...(p.failurePage ? (builder && session ? [button('Try again', IconBox, 'err', retry)] : []) : [button('See error', IconAlertTriangle, 'err', seeError)]),
                ],
            };
            break;
        }
        case 'cancelled':
            banner = { title: 'Build cancelled', sub: 'The session was deleted', tone: 'off', actions: [button('All sessions', IconArrowLeft, 'ghost', goHome)] };
            break;
        case 'stopped':
            banner = { title: 'The session stopped', sub: 'It is not running any more', tone: 'off', actions: [button('All sessions', IconArrowLeft, 'ghost', goHome)] };
            break;
        default:
            banner = { title: 'This session is not running', sub: 'It expired or was deleted, and its log went with it', tone: 'off', actions: [button('All sessions', IconArrowLeft, 'ghost', goHome)] };
    }

    // A retried session counts from its current attempt
    const steps = stepsOf(progress, state, session?.killReason, progress.startedAt, now, max, healthcheck?.enabled !== false);
    const r = ring[state];
    const KindIcon = place.kind === 'tag' ? IconTag : place.kind === 'commit' ? IconGitCommit : IconGitBranch;
    const advanced = !!managerConfiguration().advancedTerminalOutput && !!session && state !== 'missing';

    const copyItem = (key: string, label: string, icon: TIcon, value: string, hint: string) => ({
        key, icon: copied === key ? IconCheck : icon, label: copied === key ? `${label} copied` : `Copy ${label.toLowerCase()}`, hint, done: copied === key,
        run: () => { copy(`${location.origin}${value}`); setCopied(key); },
    });
    const items = session ? [
        ...(session.smartURL && session.displayName !== session.alias ? [copyItem('link', 'Link', IconClipboard, session.smartURL, '/s/…')] : []),
        copyItem('perma', 'Permalink', IconLink, session.permalink, '/p/…'),
        { key: 'json', icon: IconCode, label: 'JSON API', hint: '', done: false, run: () => window.open(state === 'failed' ? `/_polo_/api/failed/${p.uuid}` : `/_polo_/api/session/${p.uuid}`, '_blank') },
        ...(session.integrations?.tilt?.dashboards ?? []).map((d, i, all) => ({
            key: 'tilt' + d.id, icon: IconExternalLink, label: `Tilt dashboard${all.length > 1 ? ` ${i + 1}` : ''}`, hint: '', done: false,
            run: () => window.open(`${managerConfiguration().integrationsPublicURL}/tilt/${p.uuid}/${d.id}`, '_blank'),
        })),
    ] : [];

    return <div className="ph pb" data-screen-label="Build page">
        <div className="ph-main">
            <div className="ph-top">
                <a className="ph-brand" href="/_polo_/" aria-label="Polo"><PoloMark /><span className="ph-wordmark">POLO</span></a>
                <span className="ph-vsep" />
                <div className="pb-crumbs">
                    {session && <span className="app">{session.applicationName}</span>}
                    {session && <IconChevronRight size={14} className="sep" />}
                    {session && <span className="name"><KindIcon size={15} style={{ color: place.lane }} /><span>{name}</span></span>}
                </div>
                <div className="ph-top-right">
                    <a className="pb-back" href="/_polo_/" onClick={e => { e.preventDefault(); goHome(); }}><IconArrowLeft size={15} />All sessions</a>
                    {me && <>
                        <span className="ph-vsep" />
                        <span className="ph-avatar" title={`${me.name} · ${me.role}`}>{initials(me.name)}</span>
                        <a className="ph-square-btn" href="/_polo_/auth/logout" title="Sign out"><IconLogout size={17} /></a>
                    </>}
                </div>
            </div>

            <div className="pb-content">
                <div className="pb-head">
                    <div className="pb-eyebrow">
                        <span className="ph-eyebrow">Session</span>
                        <span className="id">{p.uuid.slice(0, 8)}</span>
                        {p.logsOnly && <span className="ph-badge"><IconFileText className="icon" />Logs view</span>}
                        {p.failurePage && <span className="ph-badge"><IconAlertTriangle className="icon" />Failure</span>}
                    </div>
                    <h1 className="pb-title">{name || (state === 'missing' ? 'Session not found' : ' ')}</h1>
                </div>

                <main className="pb-main">
                    <div className={`pb-banner --${banner.tone}`} role="status">
                        <span className={`pb-ring ${r.spin ? '--spin' : ''} ${state === 'waiting' ? '--breathe' : ''}`} style={{ borderColor: r.color, borderStyle: r.style }} />
                        <div className="text">
                            <span className="title">{banner.title}</span>
                            <span className="sub">{banner.sub}</span>
                        </div>
                        {session && state !== 'missing' && <span className="elapsed">{clock(end - progress.startedAt)}</span>}
                        {banner.actions.length > 0 && <div className="buttons">
                            {banner.actions.map(a => {
                                const Icon = a.icon;
                                return <button key={a.label} className={`pb-banner-btn --${a.kind}`} onClick={a.run}>{a.label}<Icon size={15} /></button>;
                            })}
                        </div>}
                    </div>

                    {state !== 'missing' && <div className="pb-steps">
                        {steps.map(s => <div key={s.label} className="pb-step">
                            <span className="bar" style={{ background: s.bar }} />
                            <div className="row">
                                <span className="label" style={{ color: s.fg }}>{s.label}</span>
                                <span className="dur" style={{ color: s.durColor }}>{s.dur}</span>
                            </div>
                            {s.dots && <div className="dots" title="Health check attempts">
                                {s.dots.map((d, i) => <span key={i} className={d.pulse ? '--pulse' : ''} style={{ borderColor: d.border, background: d.fill }} />)}
                            </div>}
                            {s.note && <span className="note">{s.note}</span>}
                        </div>)}
                    </div>}

                    {state !== 'missing' && <BuildLog logs={logs} building={active} now={now}
                        terminal={advanced ? <React.Suspense fallback=""><SessionTerminal uuid={p.uuid} /></React.Suspense> : undefined} />}
                </main>

                {session && <aside className="pb-aside">
                    <div className="pb-card">
                        <span className="ph-eyebrow">{active ? 'Building commit' : 'Commit'}</span>
                        <CommitStrip graph={graph} place={place} hash={session.commitID} ring={r} />
                        <div className="ph-quote">
                            <span className="msg">{session.commitMessage.trim() || '(no message)'}</span>
                            <span className="by"><b>~ {session.commitAuthorName}</b>  ({session.commitAuthorEmail} · {shortDate(session.commitDate)})</span>
                            <span className="hash">{session.commitID}</span>
                        </div>
                        {place.caption && <span className="caption">{place.caption}</span>}
                    </div>
                    <div className="pb-actions">
                        {items.map(item => {
                            const Icon = item.icon;
                            return <button key={item.key} className={`pb-action ${item.done ? '--done' : ''}`} onClick={item.run}>
                                <Icon size={18} /><span className="grow">{item.label}</span><span className="hint">{item.hint}</span>
                            </button>;
                        })}
                        {builder && active && p.onCancel && <>
                            <span className="pb-divider" />
                            <button className={`pb-action --danger ${armed ? '--armed' : ''}`} onClick={() => armed ? p.onCancel!() : setArmed(true)}>
                                <IconTrash size={18} /><span className="grow">{armed ? 'Click again to cancel the build' : 'Cancel build'}</span>
                            </button>
                        </>}
                    </div>
                </aside>}
            </div>

            <a className="ph-powered pb-powered" target="_blank" rel="noreferrer" href="https://github.com/wufe/polo">Powered by&nbsp;<b>@wufe/polo</b></a>
        </div>
    </div>;
};

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
function shortDate(iso: string) {
    const d = new Date(iso), p = (n: number) => String(n).padStart(2, '0');
    return `${p(d.getDate())} ${months[d.getMonth()]} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

type TStep = {
    label   : string;
    bar     : string;
    fg      : string;
    dur     : string;
    durColor: string;
    dots?   : { border: string; fill: string; pulse: boolean }[];
    note?   : string;
};

// The most dots the health check step shows; more attempts show as a count
const maxDots = 12;

function stepsOf(progress: IBuildProgress, state: TState, killReason: string | undefined, createdAt: number, now: number, max: number, healthcheck: boolean): TStep[] {
    const { failures, checkoutEnd, commandsEnd, readyAt, lastAt } = progress;
    const building = state === 'building' || state === 'degraded';
    // A failed build stops at its commands (its metrics may say they ended), a failed health check at the health check
    const phase = state === 'failed' && killReason === 'build_failed' ? Math.min(progress.phase, 1) as IBuildProgress['phase'] : progress.phase;
    const failedAt = state === 'failed' ? Math.min(phase, 2) : -1;
    const stoppedAt = state === 'cancelled' || state === 'stopped' ? phase : -1;
    const kind = (i: number) => i === failedAt ? 'fail' : i === stoppedAt && i < 3 ? 'stop'
        : i < phase || (i === 3 && phase === 3) ? 'done' : building && i === phase ? 'cur' : 'todo';
    const bars = { done: '#9b3c41', cur: '#dcd7dc', todo: '#36323a', fail: '#e07a6c', stop: '#6b636e' };
    const until = (from: number | null, to: number | null, i: number) =>
        from != null && to != null ? seconds(to - from) : from != null && kind(i) === 'cur' ? clock(now - from) : '—';
    const healthEnd = readyAt ?? (state === 'failed' && phase === 2 ? lastAt : null);
    const durs = [
        until(createdAt, checkoutEnd, 0),
        until(checkoutEnd, commandsEnd, 1),
        !healthcheck ? 'off' : phase < 2 ? '—' : commandsEnd != null && healthEnd != null ? clock(healthEnd - commandsEnd) : commandsEnd != null && kind(2) === 'cur' ? clock(now - commandsEnd) : '—',
        readyAt != null ? `at ${clock(readyAt - createdAt)}` : '—',
    ];
    return ['Checkout', 'Build', 'Health check', 'Ready'].map((label, i) => {
        const k = kind(i);
        const step: TStep = {
            label, bar: bars[k], fg: k === 'todo' ? '#756c75' : k === 'fail' ? '#f2a39a' : '#f2f0f2',
            dur: durs[i], durColor: k === 'cur' ? '#dcd7dc' : '#8b828b',
        };
        if (i === 2 && healthcheck && max > 0 && !(state === 'failed' && phase < 2)) {
            if (max <= maxDots) {
                step.dots = Array.from({ length: max }, (_, j) => {
                    const n = j + 1;
                    if (n <= failures) return { border: '#e07a6c', fill: '#e07a6c', pulse: false };
                    if (phase === 3 && n === failures + 1) return { border: '#8fc79c', fill: '#8fc79c', pulse: false };
                    if (building && phase === 2 && n === failures + 1) return { border: '#dcd7dc', fill: 'transparent', pulse: true };
                    return { border: '#38343b', fill: 'transparent', pulse: false };
                });
            } else if (building && phase === 2) {
                step.note = `attempt ${Math.min(max, failures + 1)} of ${max}`;
            } else if (failures > 0 && phase >= 2) {
                step.note = `${failures} of ${max} attempts failed`;
            }
        }
        return step;
    });
}

export default BuildPage;
