import { APIRequestResult } from '@polo/common/api/common';
import { IAPISession, untrackSessionAPI } from '@polo/common/api/session';
import { useClipboard } from '@polo/common/components/hooks/use-clipboard';
import React, { useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { HelperStatusContext } from '../contexts';
import { expiredAgeValue, noExpirationAgeValue } from '../status/helper-status-provider';
import { Icon, PoloMark } from '../icons';
import { moveHost, placeHost, placementAt, savePlacement, TPlacement } from '../placement';

type TView = 'collapsed' | 'menu' | 'confirm';

type TProps = {
    session: IAPISession;
    placement: TPlacement;
}

// Under five minutes left, the timer and its bar turn red
const expiringSeconds = 300;

const formatTime = (seconds: number) => {
    const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60), s = seconds % 60;
    return (h ? `${h}:${String(m).padStart(2, '0')}` : `${m}`) + ':' + String(s).padStart(2, '0');
};

export const HelperSession = ({ session, placement: initial }: TProps) => {
    const [view, setView] = useState<TView>('collapsed');
    const { ref, placement, handle, dragging } = useDraggable(initial);
    const [copied, setCopied] = useState<'link' | 'perma' | null>(null);
    const copyTimeout = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const copy = useClipboard();
    const { age } = useContext(HelperStatusContext);

    // The bar shows the time left out of the longest seen (the inactivity timeout)
    const total = useRef(Math.max(age, 1));
    if (age > total.current) total.current = age;
    const expires = session.age > noExpirationAgeValue && session.age > expiredAgeValue;
    const expiring = expires && age < expiringSeconds;
    const time = formatTime(Math.max(age, 0));

    useEffect(() => () => clearTimeout(copyTimeout.current), []);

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
    const leave = async () => {
        const untrack = await untrackSessionAPI();
        if (untrack.result === APIRequestResult.SUCCEEDED) {
            location.href = '/_polo_/';
        }
    };

    const timer = expires && <span className={`time ${expiring ? '--expiring' : ''}`}>{time}</span>;
    const collapse = () => setView('collapsed');

    return <div ref={ref} className={`helper ${placement.x === 'right' ? '--right' : ''} ${dragging ? '--dragging' : ''}`}>
        {/* A round button with the mark; hovered (or focused), the branch and the time too */}
        {view === 'collapsed' && <button className={`pill ${expiring ? '--expiring' : ''}`} {...handle} onClick={() => setView('menu')} aria-label="Open the Polo session helper">
            <PoloMark />
            <span className="more">
                <span className="divider" />
                <span className="name"><Icon name="branch" className="branch-icon" /><span>{session.displayName}</span></span>
                {timer}
                <Icon name="up" className="branch-icon" />
            </span>
        </button>}

        {(view === 'menu' || view === 'confirm') && <div className="panel" role="dialog" aria-label="Polo session">
            {/* The whole top row collapses it */}
            <button className="head" {...handle} onClick={collapse} aria-label="Collapse the Polo session helper">
                <span className="eyebrow">Session</span>
                <span className="icon-button" aria-hidden="true"><Icon name="down" /></span>
            </button>
            <div className="details">
                <span className="name"><Icon name="branch" className="branch-icon" /><span title={session.displayName}>{session.displayName}</span></span>
                {session.commitMessage && <span className="message" title={session.commitMessage}>{session.commitMessage.split('\n')[0]}</span>}
                <span className="ids">{session.commitID.slice(0, 7)} · {session.uuid.slice(0, 8)}</span>
            </div>
            {expires && <div className="expiry">
                <div className="row">
                    <span className="label">Expires in</span>
                    {timer}
                </div>
                <div className="bar"><div className={expiring ? '--expiring' : ''} style={{ width: `${Math.max(0, Math.min(100, age / total.current * 100))}%` }} /></div>
            </div>}

            {view === 'confirm' && <div className="confirm">
                <div>
                    <div className="title">Leave this session?</div>
                    <div className="text">You'll go back to Polo. The session keeps running until it expires.</div>
                </div>
                <div className="buttons">
                    <button className="text-button" onClick={() => setView('menu')}>Stay</button>
                    <button className="danger-button" onClick={leave}>Leave <Icon name="exit" /></button>
                </div>
            </div>}

            {view === 'menu' && <div className="actions">
                {session.smartURL && <button className="action" onClick={() => copyURL('link')}>
                    <Icon name={copied === 'link' ? 'check' : 'clipboard'} className={copied === 'link' ? '--done' : ''} />
                    {copied === 'link' ? 'Link copied' : 'Copy link'}
                </button>}
                <button className="action" onClick={() => copyURL('perma')}>
                    <Icon name={copied === 'perma' ? 'check' : 'link'} className={copied === 'perma' ? '--done' : ''} />
                    {copied === 'perma' ? 'Permalink copied' : 'Copy permalink'}
                </button>
                <button className="action" onClick={viewLogs}>
                    <Icon name="logs" /><span className="grow">View logs</span><Icon name="arrow" className="chevron" />
                </button>
                <div className="separator" />
                <button className="action --exit" onClick={() => setView('confirm')}><Icon name="exit" />Exit session</button>
            </div>}
        </div>}
    </div>;
};

/** A movement shorter than this is a click (open, collapse), not a drag */
const dragThreshold = 4;

/**
 * useDraggable lets the pill and the top row of the panel move the helper: it stays inside the
 * window minus the padding while dragged, and once dropped it keeps to the corner nearest to it,
 * at the distance it was dropped at (kept in localStorage). A window resize or a helper growing
 * (the panel opening) keeps it inside the padding.
 */
function useDraggable(initial: TPlacement) {
    const ref = useRef<HTMLDivElement>(null);
    const [placement, setPlacement] = useState(initial);
    const [dragging, setDragging] = useState(false);
    const drag = useRef<{ x: number; y: number; left: number; top: number; width: number; height: number; moved: boolean } | null>(null);
    const swallowClick = useRef(false);
    const host = () => (ref.current?.getRootNode() as ShadowRoot | undefined)?.host as HTMLElement | undefined;

    useLayoutEffect(() => {
        const h = host();
        if (!h) return;
        const place = () => { if (!drag.current?.moved) placeHost(h, placement); };
        place();
        const observer = new ResizeObserver(place);
        observer.observe(h);
        window.addEventListener('resize', place);
        return () => {
            observer.disconnect();
            window.removeEventListener('resize', place);
        };
    }, [placement]);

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
            if (!d.moved) setDragging(true);
            d.moved = true;
            moveHost(h, d.left + dx, d.top + dy, d.width, d.height);
        },
        onPointerUp: () => {
            const d = drag.current, h = host();
            drag.current = null;
            if (!d?.moved || !h) return;
            setDragging(false);
            // The click that ends a drag opens or collapses nothing
            swallowClick.current = true;
            const dropped = placementAt(h.getBoundingClientRect());
            savePlacement(dropped);
            setPlacement(dropped);
        },
        onPointerCancel: () => {
            const h = host();
            drag.current = null;
            setDragging(false);
            if (h) placeHost(h, placement);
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
