import React, { useEffect, useState } from 'react';
import { APIRequestResult } from '@polo/common/api/common';
import { failure, IConfiguredUser, promoteUserAPI } from '@polo/common/api/users';
import { IconAlertTriangle, IconCheck, IconX } from '../home/icons';

/** Promote moves users of the configuration (global.auth.users) into polo.db, where admins manage them */
export const Promote = ({ users, file, onClose, onDone }: { users: IConfiguredUser[]; file: string; onClose: () => void; onDone: () => void }) => {
    const [chosen, setChosen] = useState<Set<string>>(() => new Set(users.map(u => u.name)));
    const [results, setResults] = useState<{ name: string; ok: boolean; removed: boolean; reason?: string }[] | null>(null);
    const [busy, setBusy] = useState(false);
    useEffect(() => {
        const escape = (e: KeyboardEvent) => e.key === 'Escape' && onClose();
        window.addEventListener('keydown', escape);
        return () => window.removeEventListener('keydown', escape);
    }, [onClose]);
    const toggle = (name: string) => setChosen(c => {
        const next = new Set(c);
        if (!next.delete(name)) next.add(name);
        return next;
    });
    const promote = async () => {
        setBusy(true);
        const done: NonNullable<typeof results> = [];
        for (const name of chosen) {
            const result = await promoteUserAPI(name);
            done.push(result.result === APIRequestResult.SUCCEEDED
                ? { name, ok: true, removed: result.payload.removed }
                : { name, ok: false, removed: false, reason: result.reason });
        }
        setResults(done);
        setBusy(false);
        onDone();
    };
    return <div className="ad-backdrop" onMouseDown={e => e.target === e.currentTarget && onClose()}>
        <div className="ad-modal" role="dialog" aria-modal="true" aria-labelledby="ad-promote-title">
            <div className="ad-modal-head">
                <h2 id="ad-promote-title">Promote users of the configuration</h2>
                <button className="ad-square" onClick={onClose} title="Close"><IconX className="icon" /></button>
            </div>
            {!results && <>
                <p className="ad-modal-text">They move into polo.db with their password and role, where you can manage them;
                    Polo removes them from {file ? <span className="mono">{file}</span> : 'the configuration file'}. They sign in again once.</p>
                <div className="ad-choices">
                    {users.map(u => <label key={u.name} className="ad-choice">
                        <input type="checkbox" checked={chosen.has(u.name)} onChange={() => toggle(u.name)} />
                        <span className="grow">{u.name}</span><span className="ad-role">{u.role}</span>
                    </label>)}
                </div>
                <div className="ad-modal-actions">
                    <button className="ad-btn" onClick={onClose}>Cancel</button>
                    <button className="ad-btn --primary" disabled={busy || chosen.size === 0} onClick={promote}>
                        {busy ? 'Promoting…' : `Promote ${chosen.size === 1 ? 'the user' : `${chosen.size} users`}`}
                    </button>
                </div>
            </>}
            {results && <>
                <div className="ad-choices">
                    {results.map(r => <div key={r.name} className="ad-choice">
                        {r.ok ? <IconCheck className="icon" style={{ color: '#8fc79c' }} /> : <IconAlertTriangle className="icon" style={{ color: '#e07a6c' }} />}
                        <span className="grow">{r.name}: {!r.ok ? failure(r.reason)
                            : r.removed ? 'in polo.db, and removed from the configuration'
                            : <>in polo.db; remove them from {file ? <span className="mono">{file}</span> : 'the configuration'} by hand (Polo could not write it)</>}</span>
                    </div>)}
                </div>
                <div className="ad-modal-actions"><button className="ad-btn --primary" onClick={onClose}>Done</button></div>
            </>}
        </div>
    </div>;
};
