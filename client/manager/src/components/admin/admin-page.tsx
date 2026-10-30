import React, { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { APIPayload, APIRequestResult, unwrap } from '@polo/common/api/common';
import {
    addUserAPI, deleteUserAPI, failure, IConfiguredUser, IUser, promoteUserAPI, retrieveUsersAPI, signOutEverybodyAPI,
    signOutUserAPI, TRole, updateUserAPI,
} from '@polo/common/api/users';
import { useMe } from '@polo/common/state/me';
import { IconAlertTriangle, IconCheck, IconLogout, IconShield, IconUsers, IconX } from '../home/icons';
import { rel } from '../home/model';
import { showToast, Toast } from '../home/toast';
import { Frame } from './frame';
import '../home/home.css';
import './admin.css';

const roles: TRole[] = ['admin', 'builder', 'viewer'];
const roleText: Record<TRole, string> = {
    admin  : 'Manages the users, and builds',
    builder: 'Creates and deletes sessions',
    viewer : 'Looks',
};

/** done tells how an action went: a toast either way; true when it worked */
async function done<T>(action: Promise<APIPayload<T>>, ok: string): Promise<boolean> {
    const result = await action;
    if (result.result === APIRequestResult.SUCCEEDED) {
        showToast({ icon: IconCheck, color: '#8fc79c', text: ok });
        return true;
    }
    showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: failure(result.reason) });
    return false;
}

/**
 * AdminPage is /_polo_/admin: the users of polo.db (add, role, disable, password, sign out, delete),
 * the users of the configuration an admin promotes into polo.db, and "sign everybody out".
 */
export const AdminPage = () => {
    const { data: me } = useMe();
    const client = useQueryClient();
    const { data, error } = useQuery({ queryKey: ['users'], queryFn: () => unwrap(retrieveUsersAPI()), retry: false });
    const refresh = () => client.invalidateQueries({ queryKey: ['users'] });
    const act = useMutation({ mutationFn: async (run: () => Promise<boolean>) => run(), onSettled: refresh });
    const [adding, setAdding] = useState(false);
    const [promoting, setPromoting] = useState(false);
    useEffect(() => { document.title = 'Users · Polo'; }, []);

    if (me && me.role !== 'admin') return <Frame title="Users" section="Administration" place="users" me={me}>
        <div className="ph-empty">Only admins manage the users.</div>
    </Frame>;
    if (error) return <Frame title="Users" section="Administration" place="users" me={me}><div className="ph-empty">The users could not be read.</div></Frame>;

    return <Frame title="Users" section="Administration" place="users" me={me}>
        <div className="ph-head">
            <div className="ph-head-text">
                <h1 className="ph-title">Users</h1>
                <span className="ad-sub">Who signs in to this Polo with a name and a password, and what they may do.</span>
            </div>
            <button className="ad-btn --primary" onClick={() => setAdding(true)} disabled={adding}><IconUsers className="icon" />Add a user</button>
        </div>

        {data && data.configured.length > 0 && <div className="ph-notice ad-notice">
            <IconShield className="icon" />
            <span className="grow">
                {data.configured.length === 1 ? 'A user is' : `${data.configured.length} users are`} in the configuration
                {data.configurationFile ? <> (<span className="mono">{data.configurationFile}</span>)</> : null}: promote them into
                polo.db to manage them here.
            </span>
            <button className="ad-btn" onClick={() => setPromoting(true)}>Promote…</button>
        </div>}

        {adding && <AddUser onClose={() => setAdding(false)} onAdded={() => { setAdding(false); refresh(); }} />}

        {data && <div className="ad-table" role="table">
            <div className="ad-row --head" role="row">
                <span role="columnheader">Name</span><span role="columnheader">Role</span>
                <span role="columnheader">State</span><span role="columnheader">Changed</span><span />
            </div>
            {data.users.length === 0 && <div className="ph-empty">No users in polo.db yet.</div>}
            {data.users.map(user => <UserRow key={user.id} user={user} you={user.id === data.you}
                run={run => act.mutate(run)} busy={act.isPending} />)}
            {data.configured.map(user => <div key={`configured-${user.name}`} className="ad-row --configured" role="row">
                <span className="ad-name">{user.name}<span className="ad-tag">in the configuration</span></span>
                <span className="ad-role">{user.role}</span>
                <span className="ad-state">enabled</span>
                <span />
                <span className="ad-actions"><button className="ad-link" onClick={() => setPromoting(true)}>Promote</button></span>
            </div>)}
        </div>}

        <section className="ad-section">
            <h2 className="ph-eyebrow">Sign-ins</h2>
            <div className="ad-danger">
                <span className="grow">Signs everybody out, of every browser: they sign in again. You stay signed in, and tokens keep working.</span>
                <Confirm label="Sign everybody out" confirm="Sign them all out" icon={<IconLogout className="icon" />}
                    onConfirm={() => act.mutate(() => done(signOutEverybodyAPI(), 'Everybody is signed out'))} />
            </div>
        </section>

        {promoting && data && <Promote users={data.configured} file={data.configurationFile}
            onClose={() => setPromoting(false)} onDone={refresh} />}
        <Toast />
    </Frame>;
};

/** UserRow is a user of polo.db: role, state, password, sign-out and delete */
const UserRow = ({ user, you, run, busy }: { user: IUser; you: boolean; run: (action: () => Promise<boolean>) => void; busy: boolean }) => {
    const [password, setPassword] = useState<string | null>(null);
    return <div className={`ad-row ${user.disabled ? '--disabled' : ''}`} role="row">
        <span className="ad-name">{user.name}{you && <span className="ad-tag">you</span>}</span>
        <span>
            <select className="ad-select" value={user.role} disabled={busy} aria-label={`Role of ${user.name}`}
                onChange={e => {
                    const role = e.target.value as TRole;
                    run(() => done(updateUserAPI(user.id, { role }), `${user.name} is ${role === 'admin' ? 'an' : 'a'} ${role} now, and signed out`));
                }}>
                {roles.map(r => <option key={r} value={r} title={roleText[r]}>{r}</option>)}
            </select>
        </span>
        <span className="ad-state">{user.disabled ? 'disabled' : 'enabled'}</span>
        <span className="ad-when" title={new Date(user.updatedAt).toLocaleString()}>{rel((Date.now() - Date.parse(user.updatedAt)) / 3600e3)}</span>
        <span className="ad-actions">
            {password === null && <>
                <button className="ad-link" onClick={() => setPassword('')}>Set password</button>
                <button className="ad-link" disabled={busy}
                    onClick={() => run(() => done(updateUserAPI(user.id, { disabled: !user.disabled }), `${user.name} is ${user.disabled ? 'enabled' : 'disabled'}`))}>
                    {user.disabled ? 'Enable' : 'Disable'}
                </button>
                <button className="ad-link" disabled={busy} onClick={() => run(() => done(signOutUserAPI(user.id), `${user.name} is signed out everywhere`))}>Sign out</button>
                <Confirm label="Delete" confirm="Delete them" link onConfirm={() => run(() => done(deleteUserAPI(user.id), `${user.name} is deleted`))} />
            </>}
            {password !== null && <form className="ad-inline" onSubmit={e => {
                e.preventDefault();
                run(async () => {
                    const ok = await done(updateUserAPI(user.id, { password }), `${user.name} has a new password, and is signed out`);
                    if (ok) setPassword(null);
                    return ok;
                });
            }}>
                <input className="ad-input" type="password" autoFocus autoComplete="new-password" placeholder="10 characters at least"
                    value={password} onChange={e => setPassword(e.target.value)} aria-label={`New password of ${user.name}`} />
                <button className="ad-btn --primary" type="submit" disabled={busy || password.length === 0}>Save</button>
                <button className="ad-square" type="button" onClick={() => setPassword(null)} title="Cancel"><IconX className="icon" /></button>
            </form>}
        </span>
    </div>;
};

/** AddUser is the form of a new user of polo.db */
const AddUser = ({ onClose, onAdded }: { onClose: () => void; onAdded: () => void }) => {
    const [name, setName] = useState('');
    const [role, setRole] = useState<TRole>('builder');
    const [password, setPassword] = useState('');
    const [busy, setBusy] = useState(false);
    return <form className="ad-add" onSubmit={async e => {
        e.preventDefault();
        setBusy(true);
        const ok = await done(addUserAPI({ name: name.trim(), password, role }), `${name.trim()} is added`);
        setBusy(false);
        if (ok) onAdded();
    }}>
        <label className="ad-field"><span className="ph-eyebrow">Name</span>
            <input className="ad-input" autoFocus autoComplete="off" value={name} onChange={e => setName(e.target.value)} /></label>
        <label className="ad-field"><span className="ph-eyebrow">Role</span>
            <select className="ad-select" value={role} onChange={e => setRole(e.target.value as TRole)}>
                {roles.map(r => <option key={r} value={r}>{r}</option>)}
            </select></label>
        <label className="ad-field --grow"><span className="ph-eyebrow">Password</span>
            <input className="ad-input" type="password" autoComplete="new-password" placeholder="10 characters at least"
                value={password} onChange={e => setPassword(e.target.value)} /></label>
        <div className="ad-add-actions">
            <button className="ad-btn" type="button" onClick={onClose}>Cancel</button>
            <button className="ad-btn --primary" type="submit" disabled={busy || !name.trim() || !password}>Add</button>
        </div>
        <span className="ad-hint">{roleText[role]}. Tell them their password: they change it in their account page.</span>
    </form>;
};

/** Confirm is a button that asks once more before it acts */
const Confirm = ({ label, confirm, icon, link, onConfirm }: { label: string; confirm: string; icon?: React.ReactNode; link?: boolean; onConfirm: () => void }) => {
    const [asking, setAsking] = useState(false);
    useEffect(() => {
        if (!asking) return;
        const timeout = setTimeout(() => setAsking(false), 4000);
        return () => clearTimeout(timeout);
    }, [asking]);
    return <button className={link ? `ad-link ${asking ? '--danger' : ''}` : `ad-btn ${asking ? '--danger' : ''}`}
        onClick={() => { if (asking) { setAsking(false); onConfirm(); } else setAsking(true); }}>
        {icon}{asking ? confirm : label}
    </button>;
};

/**
 * Promote is the popup that moves users of the configuration into polo.db: chosen ones, one by one.
 * Polo removes them from the configuration file, or says to when it cannot write it.
 */
const Promote = ({ users, file, onClose, onDone }: { users: IConfiguredUser[]; file: string; onClose: () => void; onDone: () => void }) => {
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

export default AdminPage;
