import React, { useState } from 'react';
import { IGraph, IGraphCommit, ISession } from '@polo/common/state/types';
import {
    IconAlertTriangle, IconArrowsExchange, IconArrowUpRight, IconBox, IconClipboard, IconCode, IconFileText, IconLink, IconMessage, IconTrash, IconX, TIcon,
} from './icons';
import { IBoardSession, rel, short } from './model';

export type MenuTarget = { kind: 'session' | 'failure'; uuid: string; rect: DOMRect };

type TProps = {
    target   : MenuTarget;
    sessions : IBoardSession[];
    failures : ISession[];
    graph    : IGraph | undefined;
    builder  : boolean;
    onClose  : () => void;
    onEnter  : (s: IBoardSession) => void;
    onSwitch : (s: IBoardSession) => void;
    onCopy   : (label: string, path: string) => void;
    onOpen   : (ref: string | null, hash: string, commit?: IGraphCommit) => void;
    onLogs   : (uuid: string) => void;
    onJSON   : (uuid: string) => void;
    onKill   : (s: IBoardSession) => void;
    onFailure: (f: ISession) => void;
    /** Dismiss a failure (acknowledge it); absent for who may not */
    onDismiss?: (f: ISession) => void;
};

type TItem = { divider: true } | { head: string } | { icon: TIcon; label: string; run: () => void; danger?: boolean; keepOpen?: boolean };

/** SessionMenu is the options of a session (or of a failure), next to the button that opened it */
export const SessionMenu = (p: TProps) => {
    const [confirm, setConfirm] = useState(false);
    const { rect } = p.target;
    const below = window.innerHeight - rect.bottom >= 360 || window.innerHeight - rect.bottom >= rect.top;
    const maxHeight = Math.max(160, Math.round((below ? window.innerHeight - rect.bottom : rect.top) - 14));
    const position: React.CSSProperties = {
        right: Math.max(8, Math.round(window.innerWidth - rect.right)),
        top: below ? Math.round(rect.bottom + 6) : 'auto',
        bottom: below ? 'auto' : Math.round(window.innerHeight - rect.top + 6),
        maxHeight,
    };
    const refOf = (hash: string, checkout: string) =>
        p.graph?.refs.find(r => r.kind === 'branch' && r.name === checkout)?.name
        ?? p.graph?.refs.find(r => r.kind === 'branch' && r.commits.some(c => c.hash === hash))?.name ?? null;

    let title = '', sub = '';
    const items: TItem[] = [];
    let session: IBoardSession | undefined;
    if (p.target.kind === 'failure') {
        const f = p.failures.find(x => x.uuid === p.target.uuid);
        if (!f) return null;
        title = f.displayName;
        sub = `${short(f.commitID)} · failed ${rel((Date.now() - Date.parse(f.createdAt)) / 3600e3)}`;
        const ref = refOf(f.commitID, f.checkout);
        items.push(
            { icon: IconAlertTriangle, label: 'See the error', run: () => p.onFailure(f) },
            { icon: IconMessage, label: 'View commit message', run: () => p.onOpen(ref, f.commitID) },
        );
        if (p.onDismiss) items.push({ icon: IconX, label: 'Dismiss', run: () => p.onDismiss!(f) });
        if (p.builder) items.push({ divider: true }, { icon: IconBox, label: 'Create session again', run: () => p.onOpen(ref, f.commitID) });
    } else {
        session = p.sessions.find(x => x.uuid === p.target.uuid);
        if (!session) return null;
        const s = session;
        // Not serving yet: building, or built and waiting for a switch
        const building = s.state === 'building' || s.state === 'waiting';
        const ref = refOf(s.hash, s.session.checkout);
        title = s.replaces ? 'Replacement build' : s.name;
        sub = `${s.sha} · ${s.id}`;
        if (!building) items.push({ icon: IconArrowUpRight, label: 'Open the app', run: () => p.onEnter(s) }, { divider: true });
        if (s.state === 'waiting' && p.builder) items.push({ icon: IconArrowsExchange, label: 'Switch to it now', run: () => p.onSwitch(s) }, { divider: true });
        if (!building && s.session.smartURL && !s.alias) items.push({ icon: IconClipboard, label: 'Copy link', run: () => p.onCopy('Link', s.session.smartURL) });
        if (!building) items.push({ icon: IconLink, label: 'Copy permalink', run: () => p.onCopy('Permalink', s.session.permalink) });
        items.push(
            { icon: IconMessage, label: 'View commit message', run: () => p.onOpen(ref, s.hash) },
            { icon: IconFileText, label: 'View build logs', run: () => p.onLogs(s.uuid) },
            { icon: IconCode, label: 'JSON API', run: () => p.onJSON(s.uuid) },
        );
        const replacement = p.sessions.find(x => x.replaces === s.uuid);
        if (replacement) {
            items.push(
                { divider: true }, { head: `Replacement build · ${replacement.sha}` },
                { icon: IconMessage, label: 'Commit message', run: () => p.onOpen(ref, replacement.hash) },
                { icon: IconFileText, label: 'Build logs', run: () => p.onLogs(replacement.uuid) },
                { icon: IconCode, label: 'JSON API', run: () => p.onJSON(replacement.uuid) },
            );
        }
        if (p.builder) items.push({ divider: true }, { icon: IconTrash, label: building ? 'Stop and delete' : 'Delete', danger: true, keepOpen: true, run: () => setConfirm(true) });
    }

    return <>
        <div className="ph-menu-scrim" onClick={p.onClose} />
        <div className="ph-menu" style={position} role="menu">
            <div className="ph-menu-title">
                <span className="name">{title}</span>
                <span className="sub">{sub}</span>
            </div>
            {confirm && session && <div className="ph-menu-confirm">
                <p>You are going to delete the session. Are you sure?</p>
                <div className="buttons">
                    <button className="ph-small-btn" onClick={() => setConfirm(false)}>Cancel</button>
                    <button className="ph-small-btn --danger" onClick={() => { p.onClose(); p.onKill(session!); }}>Delete <IconTrash className="icon" /></button>
                </div>
            </div>}
            {!confirm && items.map((item, i) => {
                if ('divider' in item) return <div key={i} className="ph-menu-div" />;
                if ('head' in item) return <span key={i} className="ph-menu-head">{item.head}</span>;
                const Icon = item.icon;
                return <button key={i} role="menuitem" className={`ph-menu-item ${item.danger ? '--danger' : ''}`}
                    onClick={() => { if (!item.keepOpen) p.onClose(); item.run(); }}>
                    <Icon className="icon" />{item.label}
                </button>;
            })}
        </div>
    </>;
};
