import { APIRequestResult } from '@polo/common/api/common';
import { confirmSessionAPI, IAPISession, untrackSessionAPI } from '@polo/common/api/session';
import { useClipboard } from '@polo/common/components/hooks/use-clipboard';
import React, { useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { HelperStatusContext } from '../contexts';
import { expiredAgeValue, noExpirationAgeValue } from '../status/helper-status-provider';
import { Icon, PoloMark, TIconName } from '../icons';
import { loadHidden, moveHost, placeHost, placementAt, saveHidden, savePlacement, TPlacement } from '../placement';
import { NotesPanel, pendingNoteKey, useLocated } from '../review/notes-panel';
import { ReviewLayer, TSelection } from '../review/review-layer';
import { useNotes } from '../review/use-notes';
import { CommitMessage, Peek, usePeek } from './commit-message';
import { usePendingSwitch } from './use-pending-switch';
import { busyKinds, THelperActivityMode, useActivity } from './use-activity';

type TView = 'collapsed' | 'menu' | 'confirm';

type TProps = {
    session: IAPISession;
    placement: TPlacement;
    /** Its Logs leads to the build page: for who may watch the session */
    logs: boolean;
    /** What it shows of the session replacing this one (helper.activity) */
    activityMode: THelperActivityMode;
}

// Under five minutes left, the ring and the timer turn red, and the dock stays out
const expiringSeconds = 300;

// The ring around the mark: r = 12.5 in a 28px box
const ringLength = 2 * Math.PI * 12.5;

// A new commit that is live says so for 10 seconds; its ring stays green until the reload
const liveLine = 10000;

// A failure of the new commit, once seen (its Logs, the menu), unfolds no more in this tab
const seenFailureKey = 'polo-helper-seen-failure';
const loadSeenFailure = () => {
    try {
        return sessionStorage.getItem(seenFailureKey) ?? '';
    } catch {
        return '';
    }
};
const saveSeenFailure = (commitID: string) => {
    try {
        sessionStorage.setItem(seenFailureKey, commitID);
    } catch {
        // It unfolds again at the next page
    }
};

const formatTime = (seconds: number) => {
    const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60), s = seconds % 60;
    return (h ? `${h}:${String(m).padStart(2, '0')}` : `${m}`) + ':' + String(s).padStart(2, '0');
};

// Alt+Shift+P shows or hides it (the code, not the key: on a Mac, Alt+Shift+P types ∏)
const isToggleKey = (e: KeyboardEvent) => e.altKey && e.shiftKey && !e.ctrlKey && !e.metaKey && e.code === 'KeyP';
// Alt+Shift+R starts or stops reviewing (on a Mac it types ‰)
const isReviewKey = (e: KeyboardEvent) => e.altKey && e.shiftKey && !e.ctrlKey && !e.metaKey && e.code === 'KeyR';

// Typing in a field of the helper (a note being written) is not a shortcut
const typingIn = (host: Element | undefined, e: KeyboardEvent) => {
    const path = e.composedPath(), target = path[0];
    return !!host && path.includes(host) && target instanceof HTMLElement &&
        (target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName));
};

// Reviewing lasts while the tab browses the application (its pages, its reloads)
const reviewingKey = 'polo-helper-reviewing';
const loadReviewing = () => {
    try {
        return sessionStorage.getItem(reviewingKey) === '1';
    } catch {
        return false;
    }
};
const saveReviewing = (reviewing: boolean) => {
    try {
        if (reviewing) sessionStorage.setItem(reviewingKey, '1');
        else sessionStorage.removeItem(reviewingKey);
    } catch {
        // It stops at the next page
    }
};

/**
 * HelperSession is a translucent dot in a corner of the page (design: Polo Session Helper v2): its
 * ring is the time left. Hovered, it shows the branch and the timer; clicked, a compact menu.
 * It can be dragged anywhere, and hidden: tucked into the edge of the window.
 * Its Review leaves notes on the elements of the page (design: Polo Review Notes): a coding
 * agent reads them through Polo's MCP server.
 */
export const HelperSession = ({ session, placement: initial, logs, activityMode }: TProps) => {
    const [view, setView] = useState<TView>('collapsed');
    const [hidden, setHidden] = useState(loadHidden);
    const [reviewing, setReviewing] = useState(loadReviewing);
    const [notesOpen, setNotesOpen] = useState(false);
    const [selection, setSelection] = useState<TSelection>(null);
    const open = view !== 'collapsed';
    // A commit message cut short, in full over its line
    const peek = usePeek();
    const { ref, placement, handle, dragging } = useDraggable(initial, hidden, () => {
        setView('collapsed');
        setNotesOpen(false);
    });
    const notes = useNotes(session.uuid, reviewing);
    // Only builders review: a visitor (or a viewer) never gets the page's clicks taken
    const reviewMode = reviewing && notes.canWrite;
    const located = useLocated(notes.notes, reviewMode);
    const openCount = notes.notes.filter(n => !n.resolved).length;
    // A new commit built and waiting for a builder to switch to it (recycle.replace: confirm):
    // the ring breathes, and the menu offers the switch
    const pending = usePendingSwitch(session.uuid, notes.canWrite);
    const [switching, setSwitching] = useState(false);
    // What the session replacing this one does (helper.activity, design: Polo badge: session
    // activity): the bloom ring turns while it builds, starts or switches, and with expand the
    // dot unfolds by itself with a line saying it
    const { activity: act, seconds: actSeconds } = useActivity(session.uuid, activityMode);
    const busy = !!act && busyKinds.includes(act.kind);
    const settled = act?.kind === 'live' || act?.kind === 'failed';
    const actKey = act ? `${act.kind}:${act.commitID}` : '';
    const [folded, setFolded] = useState('');
    const [seenFailure, setSeenFailure] = useState(loadSeenFailure);
    useEffect(() => {
        if (act?.kind !== 'live') return;
        const timeout = setTimeout(() => setFolded(actKey), liveLine);
        return () => clearTimeout(timeout);
    }, [actKey]);
    const failureSeen = act?.kind === 'failed' && seenFailure === act.commitID;
    const seeFailure = () => {
        if (act?.kind !== 'failed') return;
        saveSeenFailure(act.commitID);
        setSeenFailure(act.commitID);
    };
    const unfolded = !!act && activityMode === 'expand' && folded !== actKey && !failureSeen;
    const [copied, setCopied] = useState<'link' | 'perma' | null>(null);
    const copyTimeout = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const copy = useClipboard();
    const { age } = useContext(HelperStatusContext);

    // The ring shows the time left out of the longest seen (the inactivity timeout)
    const total = useRef(Math.max(age, 1));
    if (age > total.current) total.current = age;
    const expires = session.age > noExpirationAgeValue && session.age > expiredAgeValue;
    const expiring = expires && age < expiringSeconds;
    const left = expires ? Math.max(0, Math.min(1, age / total.current)) : 0;
    const time = formatTime(Math.max(age, 0));

    useEffect(() => () => clearTimeout(copyTimeout.current), []);

    const review = (on: boolean) => {
        saveReviewing(on);
        setReviewing(on);
        setNotesOpen(false);
        setSelection(null);
        setView('collapsed');
    };

    const hide = (value: boolean) => {
        if (value) review(false);
        saveHidden(value);
        setHidden(value);
        setView('collapsed');
    };

    // A note of another page, picked in the list: its thread opens once its notes are read
    useEffect(() => {
        if (!reviewMode) return;
        try {
            const id = sessionStorage.getItem(pendingNoteKey);
            if (id && notes.notes.some(n => n.id === id)) {
                sessionStorage.removeItem(pendingNoteKey);
                setSelection({ note: id });
            }
        } catch {
            // No storage, no note to open
        }
    }, [reviewMode, notes.notes]);

    // Esc closes what is open, the note first, and then stops reviewing; a click outside closes
    // the menu; Alt+Shift+P hides or shows the helper, Alt+Shift+R starts or stops reviewing
    // (builders: they write the notes). The shortcuts are taken first (capture): a page whose
    // editor keeps its keys keeps the others, not these
    useEffect(() => {
        const host = (ref.current?.getRootNode() as ShadowRoot | undefined)?.host;
        const onShortcut = (e: KeyboardEvent) => {
            if (typingIn(host, e)) return;
            if (isToggleKey(e)) {
                e.preventDefault();
                e.stopPropagation();
                hide(!hidden);
            } else if (isReviewKey(e) && notes.canWrite) {
                e.preventDefault();
                e.stopPropagation();
                if (hidden) hide(false);
                review(!reviewMode);
            }
        };
        const onKey = (e: KeyboardEvent) => {
            if (e.key === 'Escape') {
                if (selection) setSelection(null);
                else if (notesOpen) setNotesOpen(false);
                else if (open) setView('collapsed');
                else if (reviewMode) review(false);
            }
        };
        // The page sees the clicks inside the shadow root as clicks on its host
        const onDown = (e: PointerEvent) => {
            if (open && host && !e.composedPath().includes(host)) setView('collapsed');
        };
        window.addEventListener('keydown', onShortcut, true);
        window.addEventListener('keydown', onKey);
        document.addEventListener('pointerdown', onDown, true);
        return () => {
            window.removeEventListener('keydown', onShortcut, true);
            window.removeEventListener('keydown', onKey);
            document.removeEventListener('pointerdown', onDown, true);
        };
    }, [open, hidden, selection, notesOpen, reviewMode, notes.canWrite]);

    const pathSuffix = () => {
        const path = location.pathname + location.search;
        return path === '/' ? '' : path;
    };
    const copyURL = (which: 'link' | 'perma') => {
        copy(`${location.origin}${which === 'link' ? session.smartURL : session.permalink}${pathSuffix()}`);
        clearTimeout(copyTimeout.current);
        setCopied(which);
        copyTimeout.current = setTimeout(() => setCopied(null), 1600);
    };
    // The log opens on the build page (its logs view), which leads back to this page
    const viewLogs = () => {
        location.href = `/_polo_/session/${session.uuid}/logs${pathSuffix()}`;
    };
    // The build page of the new session follows its start, and opens this page in it
    const switchTo = async () => {
        if (!pending) return;
        setSwitching(true);
        const result = await confirmSessionAPI(pending.uuid);
        if (result.result === APIRequestResult.SUCCEEDED) location.href = `/_polo_/session/${pending.uuid}${pathSuffix()}`;
        else setSwitching(false);
    };
    const leave = async () => {
        const untrack = await untrackSessionAPI();
        if (untrack.result === APIRequestResult.SUCCEEDED) {
            location.href = '/_polo_/';
        }
    };

    const timer = expires && <span className={`time ${expiring ? '--expiring' : ''}`} title="Time left">{time}</span>;
    const top = placement.y === 'top';
    const classes = ['helper', placement.x === 'right' && '--right', top && '--top', dragging && '--dragging',
        reviewMode && '--reviewing', (pending || act?.kind === 'waiting') && '--pending', busy && '--busy',
        act?.kind === 'live' && '--live', act?.kind === 'failed' && '--failed',
        (open || expiring || dragging || reviewMode || unfolded) && '--expanded'].filter(Boolean).join(' ');

    if (hidden) {
        return <div ref={ref} className={classes}>
            <button className="tab" onClick={() => hide(false)} title="Show Polo · Alt+Shift+P" aria-label="Show the Polo session helper" />
        </div>;
    }

    const tools: { name: string; icon: TIconName; title: string; go: () => void; done?: boolean; accent?: boolean }[] = [
        ...(session.smartURL ? [{ name: copied === 'link' ? 'Copied' : 'Link', icon: (copied === 'link' ? 'check' : 'clipboard') as TIconName, title: 'Copy link', go: () => copyURL('link'), done: copied === 'link' }] : []),
        { name: copied === 'perma' ? 'Copied' : 'Permalink', icon: copied === 'perma' ? 'check' : 'link', title: 'Copy permalink', go: () => copyURL('perma'), done: copied === 'perma' },
        ...(notes.canWrite ? [{ name: 'Review', icon: 'review' as TIconName, title: 'Leave notes on the page · Alt+Shift+R', go: () => review(true), accent: true }] : []),
        ...(logs ? [{ name: 'Logs', icon: 'logs' as TIconName, title: 'View the build log', go: viewLogs }] : []),
        { name: 'Hide', icon: 'hide', title: 'Tuck into the edge · Alt+Shift+P', go: () => hide(true) },
        { name: 'Exit', icon: 'exit', title: 'Exit the session', go: () => setView('confirm') },
    ];

    const host = () => (ref.current?.getRootNode() as ShadowRoot | undefined)?.host;
    const ring = <span className="dot">
        <svg className="ring" viewBox="0 0 28 28" aria-hidden="true">
            <circle className="track" cx="14" cy="14" r="12.5" />
            {expires && !busy && <circle className="left" cx="14" cy="14" r="12.5"
                strokeDasharray={ringLength} strokeDashoffset={(ringLength * (1 - left)).toFixed(2)} />}
        </svg>
        {/* The bloom ring: a comet of light around the mark, its haze, its spark, an aura */}
        {busy && <span className="bloom" aria-hidden="true"><i className="aura" /><i className="haze" /><i className="arc" /><i className="orbit"><b /></i></span>}
        {/* Live or failed: a whole ring of its colour, in bloom */}
        {settled && <span className="bloom --settled" aria-hidden="true"><i className="aura" /><i className="haze" /><i className="arc" /></span>}
        <PoloMark width={15} className="mark" />
        {/* Outside review, the dot keeps the count of the open notes */}
        {!reviewMode && notes.available && openCount > 0 && <span className="badge" aria-label={`${openCount} open notes`}>{openCount}</span>}
    </span>;

    const commit = act ? act.commitID.slice(0, 7) : '';
    const actTime = <span className="time">{formatTime(actSeconds)}</span>;
    const say = act && <span className="say" title={act.commitMessage || undefined}>
        {act.kind === 'building' && <>Building <b className="commit">{commit}</b>
            {act.command && act.steps ? <span className="step">{act.command} {act.step}/{act.steps}</span> : null}{actTime}</>}
        {act.kind === 'starting' && <>Starting <b className="commit">{commit}</b>{actTime}</>}
        {act.kind === 'switching' && <>Switching to <b className="commit">{commit}</b>{actTime}</>}
        {act.kind === 'waiting' && <><b className="commit">{commit}</b> is built</>}
        {act.kind === 'live' && <><b className="commit">{commit}</b> is live</>}
        {act.kind === 'failed' && <><b className="commit">{commit}</b> failed</>}
    </span>;
    const action: { label: string; tone: string; go: () => void; disabled?: boolean } | null = !act ? null
        : act.kind === 'waiting' && pending ? { label: switching ? 'Switching…' : 'Switch', tone: '--bloom', go: switchTo, disabled: switching }
        : act.kind === 'live' ? { label: 'Reload', tone: '', go: () => location.reload() }
        : act.kind === 'failed' && logs && act.session ? { label: 'Logs', tone: '--warn', go: () => {
            seeFailure();
            location.href = `/_polo_/session/failing/${act.session}`;
        } }
        : null;
    const spoken = !act ? '' : {
        building: `Polo is building ${commit}`,
        starting: `Polo is starting ${commit}`,
        switching: `Polo is switching to ${commit}`,
        waiting: `${commit} is built and waits for a switch`,
        live: `${commit} is live: reload the page to open it`,
        failed: `${commit} failed to start`,
    }[act.kind];
    const toggle = () => {
        seeFailure();
        setView(open ? 'collapsed' : 'menu');
    };

    return <><div ref={ref} className={classes}>
        <span className="sr-only" role="status">{spoken}</span>
        {reviewMode && notesOpen && <NotesPanel notes={notes} located={located} session={session}
            current={selection && 'note' in selection ? selection.note : null} open={id => setSelection({ note: id })} />}
        {open && <Peek peek={peek} />}
        {open && <div className="panel" role="dialog" aria-label="Polo session">
            <div className="details">
                <div className="row">
                    <Icon name="branch" className="branch-icon" />
                    <span className="name" title={session.displayName}>{session.displayName}</span>
                    {timer}
                </div>
                {session.commitMessage && <CommitMessage className="message" message={session.commitMessage} peek={peek} />}
                <span className="ids">{session.commitID.slice(0, 7)} · {session.uuid.slice(0, 8)}</span>
            </div>
            {pending && <div className="pending" title="Switching stops this session, then starts the new one">
                <Icon name="switch" className="switch-icon" />
                <span className="what">
                    <span className="head"><b>{pending.commitID.slice(0, 7)}</b> is built, waiting</span>
                    {pending.commitMessage && <CommitMessage className="message" message={pending.commitMessage} peek={peek} />}
                </span>
                <button className="switch-button" onClick={switchTo} disabled={switching}>{switching ? 'Switching…' : 'Switch'}</button>
            </div>}
            {view === 'menu' && <div className="tools">
                {tools.map(t => <button key={t.title} className={`tool ${t.done ? '--done' : ''} ${t.accent ? '--accent' : ''}`} onClick={t.go} title={t.title}>
                    <Icon name={t.icon} />{t.name}
                </button>)}
            </div>}
            {view === 'confirm' && <div className="confirm" title="You'll go back to Polo. The session keeps running until it expires.">
                <span className="title">Leave this session?</span>
                <button className="text-button" onClick={() => setView('menu')}>Stay</button>
                {/* No icon: with the page's own font (the helper loads none) the row fits on one line */}
                <button className="danger-button" onClick={leave}>Leave</button>
            </div>}
        </div>}

        {reviewMode
            // Reviewing: the dot opens the list of the notes, and the dock says so
            ? <div className={`dock --reviewing ${expiring ? '--expiring' : ''}`}>
                <button className="dot-button" {...handle} onClick={() => setNotesOpen(o => !o)} aria-expanded={notesOpen}
                    aria-label="All notes" title="All notes · drag to move">{ring}</button>
                <span className="divider" />
                <span className="review-group">
                    <span className="reviewing"><span className="beacon" />Reviewing</span>
                    <button className={`count ${notesOpen ? '--on' : ''}`} onClick={() => setNotesOpen(o => !o)} title="All notes" aria-label={`All notes: ${openCount} open`}>
                        <Icon name="message" />{openCount}
                    </button>
                    <button className="stop" onClick={() => review(false)} title="Stop reviewing · Esc or Alt+Shift+R" aria-label="Stop reviewing"><Icon name="close" /></button>
                </span>
            </div>
            // Something replaces the session: the line says what, away from the corner, and its
            // action (Switch, Reload, Logs) sits at its end, out of the dot's button
            : act ? <div className={`dock --activity ${open ? '--open' : ''} ${expiring ? '--expiring' : ''}`}>
                <button className="dock-main" {...handle} onClick={toggle} aria-expanded={open}
                    aria-label={open ? 'Close the Polo session helper' : 'Open the Polo session helper'} title="Polo session · drag to move">
                    {ring}
                    <span className="more">{say}</span>
                </button>
                {action && <span className="more-action">
                    <button className={`act-button ${action.tone}`} onClick={action.go} disabled={action.disabled}>{action.label}</button>
                </span>}
            </div>
            // The dot: the mark in the ring of the time left; the branch and the time unfold away from the corner
            : <button className={`dock ${open ? '--open' : ''} ${expiring ? '--expiring' : ''}`} {...handle}
                onClick={() => setView(open ? 'collapsed' : 'menu')} aria-expanded={open}
                aria-label={open ? 'Close the Polo session helper' : 'Open the Polo session helper'} title="Polo session · drag to move">
                {ring}
                <span className="more">
                    <span className="name"><Icon name="branch" className="branch-icon" /><span>{session.displayName}</span></span>
                    {timer}
                    {/* Towards the menu to open it, away from it to close it */}
                    <Icon name={open !== top ? 'down' : 'up'} className="chevron" />
                </span>
            </button>}
    </div>
        {reviewMode && <ReviewLayer notes={notes} located={located} session={session} selection={selection} select={setSelection} quiet={notesOpen} host={host} />}
    </>;
};

/** A movement shorter than this is a click (open, close), not a drag */
const dragThreshold = 4;

/**
 * useDraggable lets the dot move the helper: it stays inside the window minus the padding while
 * dragged, and once dropped it keeps to the corner nearest to it, at the distance it was dropped at
 * (kept in localStorage). A window resize or a helper growing (the menu opening) keeps it inside
 * the padding. Tucked (hidden), it sits against the side of its corner. onDragStart closes the menu.
 */
function useDraggable(initial: TPlacement, tucked: boolean, onDragStart: () => void) {
    const ref = useRef<HTMLDivElement>(null);
    const [placement, setPlacement] = useState(initial);
    const [dragging, setDragging] = useState(false);
    const drag = useRef<{ x: number; y: number; left: number; top: number; width: number; height: number; moved: boolean } | null>(null);
    const swallowClick = useRef(false);
    const host = () => (ref.current?.getRootNode() as ShadowRoot | undefined)?.host as HTMLElement | undefined;

    useLayoutEffect(() => {
        const h = host();
        if (!h) return;
        const place = () => { if (!drag.current?.moved) placeHost(h, placement, tucked); };
        place();
        const observer = new ResizeObserver(place);
        observer.observe(h);
        window.addEventListener('resize', place);
        return () => {
            observer.disconnect();
            window.removeEventListener('resize', place);
        };
    }, [placement, tucked]);

    const handle = {
        onPointerDown: (e: React.PointerEvent) => {
            const h = host();
            if (e.button !== 0 || !h) return;
            const rect = h.getBoundingClientRect();
            drag.current = { x: e.clientX, y: e.clientY, left: rect.left, top: rect.top, width: rect.width, height: rect.height, moved: false };
            e.currentTarget.setPointerCapture(e.pointerId);
        },
        onPointerMove: (e: React.PointerEvent) => {
            const d = drag.current, h = host();
            if (!d || !h) return;
            const dx = e.clientX - d.x, dy = e.clientY - d.y;
            if (!d.moved && Math.hypot(dx, dy) < dragThreshold) return;
            if (!d.moved) {
                setDragging(true);
                onDragStart();
                // Without the menu, the dock alone moves: measured again from where it is
                const dock = (e.currentTarget.closest('.dock') ?? e.currentTarget).getBoundingClientRect();
                Object.assign(d, { left: dock.left, top: dock.top, width: dock.width, height: dock.height });
            }
            d.moved = true;
            moveHost(h, d.left + dx, d.top + dy, d.width, d.height);
        },
        onPointerUp: () => {
            const d = drag.current, h = host();
            drag.current = null;
            if (!d?.moved || !h) return;
            setDragging(false);
            // The click that ends a drag opens or closes nothing
            swallowClick.current = true;
            const dropped = placementAt(h.getBoundingClientRect());
            savePlacement(dropped);
            setPlacement(dropped);
        },
        onPointerCancel: () => {
            const h = host();
            drag.current = null;
            setDragging(false);
            if (h) placeHost(h, placement, tucked);
        },
        onClickCapture: (e: React.MouseEvent) => {
            if (!swallowClick.current) return;
            swallowClick.current = false;
            e.stopPropagation();
            e.preventDefault();
        },
    };
    return { ref, placement, handle, dragging };
}
