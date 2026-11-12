import React, { useEffect, useRef, useState } from 'react';
import { IMe } from '@polo/common/state/me';
import { IApplication, ISession } from '@polo/common/state/types';
import { IconAlertTriangle, IconLoader2, IconRefresh, IconSelector, PoloMark } from './icons';
import { colors, rel, relSeconds } from './model';
import { UserLinks } from '../admin/frame';

type TProps = {
    sidebar              : boolean;
    me                   : IMe | null;
    applications         : IApplication[];
    application          : IApplication | undefined;
    /** The default one on this host: the one of default_hosts, else is_default */
    defaultApplication   : IApplication | undefined;
    sessionsByApplication: Record<string, ISession[]>;
    failures             : ISession[];
    unacknowledged       : ISession[];
    alive                : number;
    max                  : number;
    fetchedAt            : string | null;
    fetching             : boolean;
    canFetch             : boolean;
    now                  : number;
    onSelectApplication  : (name: string) => void;
    onOpenFailure        : (f: ISession) => void;
    /** Dismiss every failure not acknowledged yet; absent for who may not */
    onDismissAll?        : () => void;
    dismissing           : boolean;
    onFetch              : () => void;
};

// More cells than this and each cell stands for several sessions
const maxCells = 20;

export const TopBar = (p: TProps) => {
    const [open, setOpen] = useState<'apps' | 'failures' | null>(null);
    const bar = useRef<HTMLDivElement>(null);
    // A click anywhere else closes the dropdowns
    useEffect(() => {
        if (!open) return;
        const close = (e: MouseEvent) => {
            if (!bar.current?.contains(e.target as Node)) setOpen(null);
        };
        const escape = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(null);
        document.addEventListener('mousedown', close);
        window.addEventListener('keydown', escape);
        return () => {
            document.removeEventListener('mousedown', close);
            window.removeEventListener('keydown', escape);
        };
    }, [open]);

    const app = p.application;
    const cells = Math.min(p.max, maxCells);
    const filled = Math.round(p.alive / p.max * cells);
    const fetchError = app?.notifications?.find(n => n.type === 'git_fetch' || n.level === 'critical');
    const fetchLabel = p.fetching ? 'Fetching…' : fetchError ? 'Fetch failed'
        : p.fetchedAt ? `Fetched ${relSeconds((p.now - Date.parse(p.fetchedAt)) / 1000)}` : 'Not fetched yet';

    return <div className="ph-top" ref={bar}>
        {!p.sidebar && <>
            <a className="ph-brand" href="/_polo_/" aria-label="Polo">
                <PoloMark />
                <span className="ph-wordmark">POLO</span>
            </a>
            <span className="ph-vsep" />
        </>}
        {app && <div className="ph-dd">
            <button className="ph-app-btn" onClick={() => setOpen(open === 'apps' ? null : 'apps')} aria-haspopup="listbox" aria-expanded={open === 'apps'}>
                {app.configuration.name}
                {app === p.defaultApplication && <span className="ph-tagchip">default</span>}
                <IconSelector size={16} color="#8b828b" />
            </button>
            {open === 'apps' && <div className="ph-pop" role="listbox">
                {p.applications.map(a => <button key={a.configuration.name} role="option"
                    aria-selected={a === app}
                    className={`ph-pop-item ${a === app ? '--on' : ''}`}
                    onClick={() => { setOpen(null); p.onSelectApplication(a.configuration.name); }}>
                    <span className="stack"><span className="strong">{a.configuration.name}</span><span className="small">{a.filename}</span></span>
                    <span className="right">{(p.sessionsByApplication[a.configuration.name] ?? []).length} live</span>
                </button>)}
            </div>}
        </div>}

        <div className="ph-top-right">
            {app && <div className="ph-capacity" title="Concurrent sessions for this application">
                <div className="ph-cells">
                    {Array.from({ length: cells }, (_, i) => <span key={i} style={{ background: i < filled ? (i >= Math.floor(cells * 0.8) ? colors.failed : colors.running) : '#36323a' }} />)}
                </div>
                <span className="count">{p.alive}/{p.max}</span>
            </div>}
            {app && <div className="ph-dd">
                <button className={`ph-outline-btn ${p.unacknowledged.length ? '--alert' : ''}`} onClick={() => setOpen(open === 'failures' ? null : 'failures')}
                    aria-haspopup="menu" aria-expanded={open === 'failures'}>
                    <IconAlertTriangle size={15} />{p.unacknowledged.length ? `${p.unacknowledged.length} failed` : 'No failures'}
                    {p.unacknowledged.length > 0 && <span className="ph-alert-dot" />}
                </button>
                {open === 'failures' && <div className="ph-pop --right" role="menu">
                    <div className="ph-pop-head">
                        <span className="ph-pop-title ph-eyebrow">Failing sessions</span>
                        {p.onDismissAll && p.unacknowledged.length > 0 && <button className="ph-pop-action" disabled={p.dismissing}
                            title="They leave the board and stay in this list" onClick={p.onDismissAll}>
                            {p.dismissing && <IconLoader2 size={13} className="ph-spin" />}Dismiss {p.unacknowledged.length === 1 ? 'it' : `all ${p.unacknowledged.length}`}
                        </button>}
                    </div>
                    {p.failures.length === 0 && <span className="ph-pop-empty">No session of this application failed.</span>}
                    {p.failures.map(f => {
                        const unack = p.unacknowledged.some(u => u.uuid === f.uuid);
                        return <button key={f.uuid} role="menuitem" className="ph-pop-item ph-failure" onClick={() => { setOpen(null); p.onOpenFailure(f); }}>
                            <span className="fdot" style={{ background: unack ? '#ef5b4f' : '#6b636e' }} />
                            <span className="stack"><span className="strong">{f.displayName}</span><span className="msg">{f.commitMessage.split('\n')[0]}</span></span>
                            <span className="when">{rel((p.now - Date.parse(f.createdAt)) / 3600e3)}</span>
                        </button>;
                    })}
                </div>}
            </div>}
            {app && <button className={`ph-text-btn ${fetchError && !p.fetching ? '--error' : ''}`} onClick={p.onFetch} disabled={!p.canFetch || p.fetching}
                title={fetchError ? fetchError.description : p.canFetch ? 'Fetch the remote now' : undefined}>
                {p.fetching ? <IconLoader2 size={15} className="ph-spin" /> : fetchError ? <IconAlertTriangle size={15} /> : <IconRefresh size={15} />}{fetchLabel}
            </button>}
            {!p.sidebar && p.me && <>
                <span className="ph-vsep" />
                <UserLinks me={p.me} />
            </>}
        </div>
    </div>;
};
