import { APIRequestResult } from '@polo/common/api/common';
import { IAPISession, retrieveLogsAndStatusAPI, untrackSessionAPI } from '@polo/common/api/session';
import { ISessionLog } from '@polo/common/state/types';
import { useClipboard } from '@polo/common/components/hooks/use-clipboard';
import React, { useContext, useEffect, useRef, useState } from 'react';
import { HelperStatusContext } from '../contexts';
import { expiredAgeValue, noExpirationAgeValue } from '../status/helper-status-provider';
import { Icon, PoloMark } from '../icons';

type TView = 'collapsed' | 'menu' | 'confirm' | 'logs';

type TProps = {
    session: IAPISession;
    right?: boolean;
}

// Under five minutes left, the timer and its bar turn red
const expiringSeconds = 300;

const formatTime = (seconds: number) => {
    const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60), s = seconds % 60;
    return (h ? `${h}:${String(m).padStart(2, '0')}` : `${m}`) + ':' + String(s).padStart(2, '0');
};

const levelColors: Record<string, string> = {
    info: 'var(--ok)', warn: 'var(--ok)', stderr: 'var(--warn)', error: 'var(--warn)', critical: 'var(--warn)',
    stdin: 'var(--faint)', stdout: 'var(--faint)', debug: 'var(--fainter)', trace: 'var(--fainter)',
};

const ansi = /\x1b\[[0-9;?]*[A-Za-z]/g;

export const HelperSession = ({ session, right }: TProps) => {
    const [view, setView] = useState<TView>('collapsed');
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
    const leave = async () => {
        const untrack = await untrackSessionAPI();
        if (untrack.result === APIRequestResult.SUCCEEDED) {
            location.href = '/_polo_/';
        }
    };

    const timer = expires && <span className={`time ${expiring ? '--expiring' : ''}`}>{time}</span>;
    const collapse = () => setView('collapsed');

    return <div className={`helper ${right ? '--right' : ''}`}>
        {view === 'collapsed' && <button className="pill" onClick={() => setView('menu')} aria-label="Open the Polo session helper">
            <PoloMark />
            <span className="divider" />
            <span className="name"><Icon name="branch" className="branch-icon" /><span>{session.displayName}</span></span>
            {timer}
            <Icon name="up" className="branch-icon" />
        </button>}

        {(view === 'menu' || view === 'confirm') && <div className="panel" role="dialog" aria-label="Polo session">
            <div className="head">
                <span className="eyebrow">Session</span>
                <button className="icon-button" onClick={collapse} aria-label="Close"><Icon name="down" /></button>
            </div>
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
                <button className="action" onClick={() => setView('logs')}>
                    <Icon name="logs" /><span className="grow">View logs</span><Icon name="right" className="chevron" />
                </button>
                <div className="separator" />
                <button className="action --exit" onClick={() => setView('confirm')}><Icon name="exit" />Exit session</button>
            </div>}
        </div>}

        {view === 'logs' && <div className="panel --logs" role="dialog" aria-label="Build logs">
            <div className="logs-head">
                <button className="icon-button" onClick={() => setView('menu')} aria-label="Back"><Icon name="back" /></button>
                <span className="title">Build logs</span>
                <span className="branch"><Icon name="branch" /><span>{session.displayName}</span></span>
                {timer || <span className="time" />}
                <button className="icon-button" onClick={collapse} aria-label="Close"><Icon name="down" /></button>
            </div>
            <HelperLogs uuid={session.uuid} />
        </div>}
    </div>;
};

/** HelperLogs follows the logs of the session while it is shown, newest at the bottom */
const HelperLogs = ({ uuid }: { uuid: string }) => {
    const [logs, setLogs] = useState<ISessionLog[] | null>(null);
    const container = useRef<HTMLDivElement>(null);
    const stick = useRef(true);

    useEffect(() => {
        let cancelled = false;
        let timeout: ReturnType<typeof setTimeout> | undefined;
        const known = new Map<string, ISessionLog>();
        const poll = async () => {
            const last = Array.from(known.keys()).pop();
            const response = await retrieveLogsAndStatusAPI(uuid, last);
            if (cancelled) return;
            if (response.result === APIRequestResult.SUCCEEDED) {
                let changed = known.size === 0;
                for (const log of response.payload.logs) {
                    if (!known.has(log.uuid)) {
                        known.set(log.uuid, log);
                        changed = true;
                    }
                }
                if (changed) setLogs(Array.from(known.values()));
            } else {
                setLogs(logs => logs ?? []);
            }
            timeout = setTimeout(poll, 2000);
        };
        poll();
        return () => {
            cancelled = true;
            clearTimeout(timeout);
        };
    }, [uuid]);

    // Follows the end, unless the reader scrolled up
    useEffect(() => {
        const el = container.current;
        if (el && stick.current) el.scrollTop = el.scrollHeight;
    }, [logs]);

    return <div className="logs" ref={container}
        onScroll={e => {
            const el = e.currentTarget;
            stick.current = el.scrollTop + el.clientHeight >= el.scrollHeight - 24;
        }}>
        {logs === null && <span className="empty">Loading…</span>}
        {logs !== null && logs.length === 0 && <span className="empty">No logs.</span>}
        {logs?.map(log => <div className="log" key={log.uuid}>
            <span className="when">{new Date(log.when).toLocaleTimeString([], { hour12: false })}</span>
            <span className="level" style={{ color: levelColors[log.type] ?? 'var(--faint)' }}>{log.type}</span>
            <span className="message">{log.message.replace(ansi, '')}</span>
        </div>)}
    </div>;
};
