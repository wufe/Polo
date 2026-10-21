import { APIRequestResult } from '@polo/common/api/common';
import { IAPISession, untrackSessionAPI } from '@polo/common/api/session';
import { useClipboard } from '@polo/common/components/hooks/use-clipboard';
import React, { useContext, useEffect, useRef, useState } from 'react';
import { HelperStatusContext } from '../contexts';
import { expiredAgeValue, noExpirationAgeValue } from '../status/helper-status-provider';
import { Icon, PoloMark } from '../icons';

type TView = 'collapsed' | 'menu' | 'confirm';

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

    return <div className={`helper ${right ? '--right' : ''}`}>
        {view === 'collapsed' && <button className="pill" onClick={() => setView('menu')} aria-label="Open the Polo session helper">
            <PoloMark />
            <span className="divider" />
            <span className="name"><Icon name="branch" className="branch-icon" /><span>{session.displayName}</span></span>
            {timer}
            <Icon name="up" className="branch-icon" />
        </button>}

        {(view === 'menu' || view === 'confirm') && <div className="panel" role="dialog" aria-label="Polo session">
            {/* The whole top row collapses it */}
            <button className="head" onClick={collapse} aria-label="Collapse the Polo session helper">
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
