import React, { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIPayload, APIRequestResult, unwrap } from '@polo/common/api/common';
import {
    addUserAPI, deleteUserAPI, failure, IBrowser, IUser, retrieveUsersAPI, signOutBrowserAPI, signOutEverybodyAPI, signOutUserAPI, TRole,
    updateUserAPI,
} from '@polo/common/api/users';
import { useMe } from '@polo/common/state/me';
import {
    IconAlertTriangle, IconCheck, IconChevronDown, IconChevronUp, IconCircleCheck, IconCopy, IconDeviceDesktop, IconDeviceLaptop,
    IconDeviceMobile, IconEye, IconEyeOff, IconKey, IconLock, IconLogout, IconRefresh, IconSearch, IconShield, IconTool, IconTrash,
    IconUserCheck, IconUserOff, IconUserPlus, IconX, TIcon,
} from '../home/icons';
import { showToast, Toast } from '../home/toast';
import { Frame } from './frame';
import { Promote } from './promote';
import '../home/home.css';
import './admin.css';
import './users.css';

const roles: TRole[] = ['admin', 'builder', 'viewer'];
const roleInfo: Record<TRole, { label: string; text: string; icon: TIcon }> = {
    admin  : { label: 'Admin', text: 'Everything a builder does, plus users, access and the configuration.', icon: IconShield },
    builder: { label: 'Builder', text: 'Creates and deletes sessions, writes review notes.', icon: IconTool },
    viewer : { label: 'Viewer', text: 'Opens the sessions and the builds. Changes nothing.', icon: IconEye },
};
const minPassword = 10;

/** ago is how long ago a time was, as the page says it */
const ago = (time: string | null | undefined) => {
    if (!time) return '—';
    const minutes = (Date.now() - Date.parse(time)) / 60e3;
    if (minutes < 1) return 'now';
    if (minutes < 60) return `${Math.round(minutes)} min ago`;
    const hours = minutes / 60;
    if (hours < 24) return `${Math.round(hours)} h ago`;
    const days = hours / 24;
    if (days < 2) return 'yesterday';
    if (days < 14) return `${Math.round(days)} days ago`;
    if (days < 60) return `${Math.round(days / 7)} weeks ago`;
    if (days < 730) return `${Math.round(days / 30)} months ago`;
    return `${Math.round(days / 365)} years ago`;
};

/** device is what a browser's user agent says of it: Chrome on macOS */
const device = (agent: string): { label: string; icon: TIcon } => {
    const browser = /Edg\//.test(agent) ? 'Edge' : /Firefox\//.test(agent) ? 'Firefox' : /Chrome\//.test(agent) ? 'Chrome'
        : /Safari\//.test(agent) ? 'Safari' : agent.split(/[/ ]/)[0] || 'A browser';
    const system = /iPhone/.test(agent) ? 'iPhone' : /iPad/.test(agent) ? 'iPad' : /Android/.test(agent) ? 'Android'
        : /Mac OS X|Macintosh/.test(agent) ? 'macOS' : /Windows/.test(agent) ? 'Windows' : /Linux/.test(agent) ? 'Linux' : '';
    const icon = /iPhone|Android|iPad/.test(system) ? IconDeviceMobile : system === 'macOS' ? IconDeviceLaptop : IconDeviceDesktop;
    return { label: system ? `${browser} on ${system}` : browser, icon };
};

/** generate is a password to hand over: 16 characters easy to read, in groups of four */
const generate = () => {
    const alphabet = 'abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789';
    const values = crypto.getRandomValues(new Uint32Array(16));
    return Array.from(values, (v, i) => alphabet[v % alphabet.length] + (i % 4 === 3 && i < 15 ? '-' : '')).join('');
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

const copy = (text: string) => navigator.clipboard?.writeText(text);

/** A password handed over once: shown right after it is set */
type THanded = { id: string; title: string; value: string };

/**
 * AdminPage is /_polo_/admin/users (design: Polo Admin Users): what each role may, the users of
 * polo.db (role, browsers, password, disable, delete), adding one, the users of the configuration
 * an admin promotes into polo.db, and "sign everybody out"
 */
export const AdminPage = () => {
    const { data: me } = useMe();
    const client = useQueryClient();
    const { data, error } = useQuery({ queryKey: ['users'], queryFn: () => unwrap(retrieveUsersAPI()), retry: false, refetchInterval: 30e3 });
    const refresh = () => client.invalidateQueries({ queryKey: ['users'] });
    const [adding, setAdding] = useState(false);
    const [promoting, setPromoting] = useState(false);
    const [open, setOpen] = useState<string | null>(null);
    const [query, setQuery] = useState('');
    const [onlyDisabled, setOnlyDisabled] = useState(false);
    const [handed, setHanded] = useState<THanded | null>(null);
    const [armedAll, setArmedAll] = useState(false);
    useEffect(() => { document.title = 'Users · Polo'; }, []);
    useEffect(() => {
        if (!armedAll) return;
        const timeout = setTimeout(() => setArmedAll(false), 4000);
        return () => clearTimeout(timeout);
    }, [armedAll]);

    if (me && me.role !== 'admin') return <Frame title="Users" section="Administration" place="users" me={me}>
        <div className="ph-empty">Only admins manage the users.</div>
    </Frame>;
    if (error) return <Frame title="Users" section="Administration" place="users" me={me}><div className="ph-empty">The users could not be read.</div></Frame>;

    const users = data?.users ?? [];
    const admins = users.filter(u => u.role === 'admin' && !u.disabled).length;
    const disabled = users.filter(u => u.disabled).length;
    // You first, then by name (as Polo lists them)
    const shown = users.filter(u => (!onlyDisabled || u.disabled) && u.name.toLowerCase().includes(query.trim().toLowerCase()))
        .sort((a, b) => Number(b.id === data?.you) - Number(a.id === data?.you));
    const others = users.filter(u => u.id !== data?.you);
    const otherBrowsers = others.reduce((n, u) => n + u.browsers.length, 0);
    const people = others.filter(u => u.browsers.length > 0).length;

    return <Frame title="Users" section="Administration" place="users" me={me}>
        <div className="ph-head">
            <div className="ph-head-text">
                <h1 className="ph-title">Users</h1>
                <span className="ad-sub">People who sign in to this Polo with a name and a password, and what each of them may do.</span>
            </div>
            <button className="us-primary" onClick={() => setAdding(true)} disabled={adding}><IconUserPlus className="icon" />Add a user</button>
        </div>

        <div className="us-roles">
            {roles.map(role => {
                const { label, text, icon: Icon } = roleInfo[role];
                return <div key={role} className={`us-role-card --${role}`}>
                    <div className="us-role-card-head">
                        <span className="us-role-icon"><Icon className="icon" /></span>
                        <span className="us-role-name">{label}</span>
                        <span className="us-role-count">{users.filter(u => u.role === role && !u.disabled).length}</span>
                    </div>
                    <span className="us-role-text">{text}</span>
                </div>;
            })}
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

        {adding && <AddUser taken={users.map(u => u.name.toLowerCase())} onClose={() => setAdding(false)}
            onAdded={(user, password) => {
                setAdding(false);
                setQuery('');
                setOnlyDisabled(false);
                setOpen(user.id);
                setHanded({ id: user.id, title: `${user.name} can sign in with`, value: password });
                refresh();
            }} />}

        {data && <section className="us-table">
            <div className="us-table-bar">
                <span className="us-table-count">{shown.length} of {users.length} users</span>
                <span className="ad-spacer" />
                {disabled > 0 && <button className={`us-filter ${onlyDisabled ? '--on' : ''}`} onClick={() => setOnlyDisabled(!onlyDisabled)} aria-pressed={onlyDisabled}>
                    <IconUserOff className="icon" />Disabled<small>{disabled}</small></button>}
                <label className="us-search"><IconSearch className="icon" />
                    <input value={query} onChange={e => setQuery(e.target.value)} placeholder="Find a user" spellCheck={false} /></label>
            </div>
            <div className="us-row --head" role="row">
                <span>User</span><span>Role</span><span>Signed in</span><span>Last seen</span><span />
            </div>
            {shown.map(user => <UserRow key={user.id} user={user} you={user.id === data.you} lastAdmin={user.role === 'admin' && !user.disabled && admins <= 1}
                open={open === user.id} toggle={() => { setOpen(open === user.id ? null : user.id); setHanded(null); }}
                handed={handed?.id === user.id ? handed : null} setHanded={setHanded} refresh={refresh} />)}
            {shown.length === 0 && <div className="ph-empty">{users.length ? 'Nobody matches.' : 'No users in polo.db yet.'}</div>}
            {data.configured.map(user => <div key={`configured-${user.name}`} className="us-row --configured" role="row">
                <span className="us-user"><span className="us-avatar">{user.name.slice(0, 2).toUpperCase()}</span>
                    <span className="us-user-text"><span className="us-user-name">{user.name}<span className="us-tag">in the configuration</span></span>
                        <span className="us-user-sub">{roleInfo[user.role].label}</span></span></span>
                <span className="us-role-static">{roleInfo[user.role].label}</span>
                <span className="us-status-sub">Managed in the file</span>
                <span />
                <span className="us-row-end"><button className="ad-link" onClick={() => setPromoting(true)}>Promote</button></span>
            </div>)}
        </section>}

        <section className="us-everybody">
            <IconLogout className="icon" />
            <div className="us-everybody-text">
                <span>Sign everybody out</span>
                <span>{otherBrowsers
                    ? `${otherBrowsers} browser${otherBrowsers === 1 ? '' : 's'} of ${people} ${people === 1 ? 'person' : 'people'} ${otherBrowsers === 1 ? 'is' : 'are'} signed in besides you. They sign in again; you stay signed in, and tokens keep working.`
                    : 'Nobody else is signed in with a password right now. Everybody signs in again (OIDC too); you stay signed in, and tokens keep working.'}</span>
            </div>
            <button className={`us-everybody-button ${armedAll ? '--armed' : ''}`} onClick={async () => {
                if (!armedAll) return setArmedAll(true);
                setArmedAll(false);
                await done(signOutEverybodyAPI(), 'Everybody is signed out');
                refresh();
            }}>{armedAll ? 'Sign them all out' : 'Sign everybody out'}</button>
        </section>

        {promoting && data && <Promote users={data.configured} file={data.configurationFile} onClose={() => setPromoting(false)} onDone={refresh} />}
        <Toast />
    </Frame>;
};

/** status is what the row says of a user's sign-ins */
const status = (user: IUser) => {
    if (user.disabled) return { kind: 'disabled', text: 'Disabled', sub: user.disabledAt ? (ago(user.disabledAt) === 'now' ? 'just now' : ago(user.disabledAt)) : '' };
    if (user.browsers.length) return { kind: 'in', text: 'Signed in', sub: `${user.browsers.length} browser${user.browsers.length === 1 ? '' : 's'}` };
    if (!user.lastSeenAt) return { kind: 'never', text: 'Hasn’t signed in yet', sub: user.temporaryPassword ? 'Has a temporary password' : '' };
    return { kind: 'out', text: 'Signed out', sub: '' };
};

/** UserRow is a user of polo.db, and when open what can be done with them */
const UserRow = ({ user, you, lastAdmin, open, toggle, handed, setHanded, refresh }: {
    user: IUser; you: boolean; lastAdmin: boolean; open: boolean; toggle: () => void;
    handed: THanded | null; setHanded: (handed: THanded | null) => void; refresh: () => void;
}) => {
    const [menu, setMenu] = useState(false);
    const [settingPassword, setSettingPassword] = useState(false);
    const [armedDelete, setArmedDelete] = useState(false);
    const state = status(user);
    const role = roleInfo[user.role];
    const others = user.browsers.filter(b => !b.current).length;
    const setRole = async (next: TRole) => {
        setMenu(false);
        if (next === user.role) return;
        await done(updateUserAPI(user.id, { role: next }), `${user.name} is now ${next === 'admin' ? 'an admin' : `a ${next}`}`);
        refresh();
    };
    const created = [
        user.createdBy ? `Added by ${user.createdBy}, ${ago(user.createdAt)}.` : `Created ${ago(user.createdAt)}.`,
        user.disabled && user.disabledAt ? `Disabled ${ago(user.disabledAt)}.` : '',
    ].join(' ');

    return <div className={`us-entry ${open ? '--open' : ''} ${user.disabled ? '--disabled' : ''}`}>
        <div className="us-row" role="row" onClick={toggle}>
            <span className="us-user">
                <span className={`us-avatar --${user.role}`}>{user.name.slice(0, 2).toUpperCase()}</span>
                <span className="us-user-text">
                    <span className="us-user-name">{user.name}{you && <span className="us-tag">you</span>}</span>
                    <span className="us-user-sub">{role.label}{you ? ' · signed in here' : ''}</span>
                </span>
            </span>
            <span className="us-role-cell" onClick={e => e.stopPropagation()}>
                <button className={`us-role-pill --${user.role}`} onClick={() => !lastAdmin && setMenu(!menu)} aria-expanded={menu}
                    title={lastAdmin ? 'The only admin stays an admin: make another one first' : 'Change the role'}>
                    <span className="us-dot" />{role.label}{lastAdmin ? <IconLock className="icon" /> : <IconChevronDown className="icon" />}
                </button>
                {menu && <div className="us-menu" role="menu" onMouseLeave={() => setMenu(false)}>
                    {roles.map(r => <button key={r} role="menuitemradio" aria-checked={r === user.role} className={`us-menu-item ${r === user.role ? '--on' : ''}`} onClick={() => setRole(r)}>
                        <span className={`us-dot --${r}`} /><span><b>{roleInfo[r].label}</b><small>{roleInfo[r].text}</small></span>
                    </button>)}
                </div>}
            </span>
            <span className={`us-status --${state.kind}`}>
                <span className="us-status-dot" />
                <span className="us-status-text"><span>{state.text}</span>{state.sub && <small>{state.sub}</small>}</span>
            </span>
            <span className="us-seen mono">{ago(user.lastSeenAt)}</span>
            <span className="us-row-end">{open ? <IconChevronUp className="icon" /> : <IconChevronDown className="icon" />}</span>
        </div>
        {open && <div className="us-details">
            <div className="us-detail">
                <span className="us-detail-title">Browsers <small>{user.browsers.length}</small></span>
                {user.browsers.map(browser => <Browser key={browser.id} browser={browser} onOut={async () => {
                    await done(signOutBrowserAPI(user.id, browser.id), `Signed ${user.name} out of ${device(browser.userAgent).label}`);
                    refresh();
                }} />)}
                {user.browsers.length === 0 && <span className="us-muted">{user.disabled ? 'Disabled accounts can’t sign in.' : user.lastSeenAt ? 'Not signed in anywhere.' : 'Not signed in yet.'}</span>}
                {others > 1 && !you && <button className="us-outline" onClick={async () => {
                    await done(signOutUserAPI(user.id), `Signed ${user.name} out of ${user.browsers.length} browsers`);
                    refresh();
                }}><IconLogout className="icon" />Sign out of all {user.browsers.length}</button>}
            </div>
            <div className="us-detail">
                <span className="us-detail-title">Password</span>
                {handed
                    ? <Handed handed={handed} onClose={() => setHanded(null)} />
                    : settingPassword
                        ? <PasswordForm you={you} browsers={user.browsers.length} onCancel={() => setSettingPassword(false)} onSave={async (password, temporary, signOut) => {
                            const ok = await done(updateUserAPI(user.id, { password, temporary, signOut }), `${user.name} has a new password${signOut ? ', and is signed out' : ''}`);
                            if (ok) {
                                setSettingPassword(false);
                                setHanded({ id: user.id, title: `New password for ${user.name}${signOut ? ', signed out' : ''}`, value: password });
                                refresh();
                            }
                        }} />
                        : <div className="us-password-idle">
                            <span><span>{user.passwordChangedAt ? `${user.temporaryPassword ? 'Set' : 'Changed'} ${ago(user.passwordChangedAt)}` : 'Set before Polo kept the date'}</span>
                                {user.temporaryPassword && <small>A new one is asked at the next sign-in</small>}</span>
                            <button className="us-soft" onClick={() => setSettingPassword(true)}><IconKey className="icon" />Set password</button>
                        </div>}
            </div>
            <div className="us-detail">
                <span className="us-detail-title">Account</span>
                <span className="us-muted">{created}</span>
                {(you || lastAdmin) && <span className="us-note"><IconLock className="icon" />{you ? 'You can’t disable or delete yourself.' : 'The only admin can’t be disabled or deleted.'}</span>}
                {!you && !lastAdmin && <div className="us-account-actions">
                    <button className="us-outline" onClick={async () => {
                        const next = !user.disabled;
                        await done(updateUserAPI(user.id, { disabled: next }),
                            next ? (user.browsers.length ? `Disabled ${user.name} and signed them out` : `Disabled ${user.name}`) : `${user.name} can sign in again`);
                        refresh();
                    }}>{user.disabled ? <IconUserCheck className="icon" /> : <IconUserOff className="icon" />}{user.disabled ? 'Enable' : 'Disable'}</button>
                    <button className={`us-danger ${armedDelete ? '--armed' : ''}`} onMouseLeave={() => setArmedDelete(false)} onClick={async () => {
                        if (!armedDelete) return setArmedDelete(true);
                        await done(deleteUserAPI(user.id), `Deleted ${user.name}`);
                        refresh();
                    }}><IconTrash className="icon" />{armedDelete ? `Delete ${user.name} for good` : 'Delete'}</button>
                </div>}
            </div>
        </div>}
    </div>;
};

const Browser = ({ browser, onOut }: { browser: IBrowser; onOut: () => void }) => {
    const { label, icon: Icon } = device(browser.userAgent);
    return <div className="us-browser">
        <Icon className="icon" />
        <span className="us-browser-text"><span>{label}</span><small>{browser.address} · {ago(browser.lastSeenAt)}</small></span>
        {browser.current ? <span className="us-current">This browser</span> : <button className="us-soft" onClick={onOut}>Sign out</button>}
    </div>;
};

/** Handed is a password just set, shown once to be handed over */
const Handed = ({ handed, onClose }: { handed: THanded; onClose: () => void }) => {
    const [copied, setCopied] = useState(false);
    return <div className="us-handed">
        <span className="us-handed-title"><IconCircleCheck className="icon" />{handed.title}</span>
        <div className="us-secret"><span className="mono">{handed.value}</span>
            <button onClick={() => { copy(handed.value); setCopied(true); }}>{copied ? <IconCheck className="icon" /> : <IconCopy className="icon" />}{copied ? 'Copied' : 'Copy'}</button></div>
        <div className="us-handed-foot"><span>Hand it over yourself: Polo won’t show it again.</span><button onClick={onClose}>Done</button></div>
    </div>;
};

/** PasswordChoice is a password generated or typed, and whether it is asked again at the next sign-in */
const PasswordChoice = ({ setValue, temporary, setTemporary, extra }: {
    setValue: (value: string) => void; temporary: boolean; setTemporary: (temporary: boolean) => void; extra?: React.ReactNode;
}) => {
    const [mode, setMode] = useState<'generate' | 'type'>('generate');
    const [generated, setGenerated] = useState(generate);
    const [typed, setTyped] = useState('');
    const [show, setShow] = useState(false);
    const [copied, setCopied] = useState(false);
    useEffect(() => setValue(mode === 'generate' ? generated : typed), [mode, generated, typed]);
    return <div className="us-password">
        <div className="us-segments" role="tablist">
            <button role="tab" aria-selected={mode === 'generate'} className={mode === 'generate' ? '--on' : ''} onClick={() => setMode('generate')}>Generate</button>
            <button role="tab" aria-selected={mode === 'type'} className={mode === 'type' ? '--on' : ''} onClick={() => setMode('type')}>Type one</button>
        </div>
        {mode === 'generate'
            ? <div className="us-secret"><span className="mono">{generated}</span>
                <button title="Another one" onClick={() => { setGenerated(generate()); setCopied(false); }}><IconRefresh className="icon" /></button>
                <button onClick={() => { copy(generated); setCopied(true); }}>{copied ? <IconCheck className="icon" /> : <IconCopy className="icon" />}{copied ? 'Copied' : 'Copy'}</button></div>
            : <>
                <div className="us-secret --input">
                    <input type={show ? 'text' : 'password'} value={typed} onChange={e => setTyped(e.target.value)} autoComplete="new-password"
                        spellCheck={false} placeholder={`${minPassword} characters at least`} aria-label="Password" />
                    <button title="Show or hide" onClick={() => setShow(!show)}>{show ? <IconEyeOff className="icon" /> : <IconEye className="icon" />}</button>
                </div>
                <span className={`us-hint ${typed.length >= minPassword ? '--ok' : ''}`}>{!typed.length ? `${minPassword} characters at least`
                    : typed.length >= minPassword ? 'Long enough' : `${minPassword - typed.length} more character${minPassword - typed.length === 1 ? '' : 's'}`}</span>
            </>}
        <label className="us-check"><input type="checkbox" checked={temporary} onChange={e => setTemporary(e.target.checked)} />Ask for a new password at the next sign-in</label>
        {extra}
    </div>;
};

const PasswordForm = ({ you, browsers, onCancel, onSave }: {
    you: boolean; browsers: number; onCancel: () => void; onSave: (password: string, temporary: boolean, signOut: boolean) => Promise<void>;
}) => {
    const [password, setPassword] = useState('');
    const [temporary, setTemporary] = useState(!you);
    const [signOut, setSignOut] = useState(true);
    const [busy, setBusy] = useState(false);
    const valid = [...password].length >= minPassword;
    return <div className="us-password-form">
        <PasswordChoice setValue={setPassword} temporary={temporary} setTemporary={setTemporary}
            extra={browsers > 0 && !you && <label className="us-check"><input type="checkbox" checked={signOut} onChange={e => setSignOut(e.target.checked)} />
                Sign them out of {browsers === 1 ? 'their browser' : `their ${browsers} browsers`}</label>} />
        <div className="us-form-actions">
            <button className="us-text-button" onClick={onCancel}>Cancel</button>
            <button className="us-primary --small" disabled={!valid || busy} onClick={async () => {
                setBusy(true);
                await onSave(password, temporary, browsers > 0 && !you && signOut);
                setBusy(false);
            }}>Set password</button>
        </div>
    </div>;
};

/** AddUser is the form of a new user */
const AddUser = ({ taken, onClose, onAdded }: { taken: string[]; onClose: () => void; onAdded: (user: IUser, password: string) => void }) => {
    const [name, setName] = useState('');
    const [role, setRole] = useState<TRole>('builder');
    const [password, setPassword] = useState('');
    const [temporary, setTemporary] = useState(true);
    const [busy, setBusy] = useState(false);
    const trimmed = name.trim();
    const nameTaken = taken.includes(trimmed.toLowerCase());
    const valid = trimmed.length > 0 && trimmed.length <= 64 && !nameTaken && [...password].length >= minPassword;
    const add = async () => {
        setBusy(true);
        const result = await addUserAPI({ name: trimmed, password, role, temporary });
        setBusy(false);
        if (result.result === APIRequestResult.SUCCEEDED) {
            showToast({ icon: IconCheck, color: '#8fc79c', text: `${trimmed} is added` });
            onAdded(result.payload, password);
        } else {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: failure(result.reason) });
        }
    };
    return <section className="us-add" aria-label="New user">
        <div className="us-add-head"><IconUserPlus className="icon" /><span>New user</span><span className="ad-spacer" />
            <button className="ad-square" onClick={onClose} title="Close"><IconX className="icon" /></button></div>
        <div className="us-add-body">
            <div className="us-add-column">
                <label className="us-label" htmlFor="us-new-name">Name</label>
                <input id="us-new-name" className="ad-input us-name-input" value={name} onChange={e => setName(e.target.value)} placeholder="marta"
                    spellCheck={false} autoComplete="off" autoFocus />
                <span className={`us-hint ${nameTaken ? '--bad' : ''}`}>{nameTaken ? 'Another user has that name.' : 'What they type to sign in.'}</span>
                <span className="us-label">Role</span>
                <div className="us-role-choices" role="radiogroup">
                    {roles.map(r => <button key={r} role="radio" aria-checked={role === r} className={`us-role-choice --${r} ${role === r ? '--on' : ''}`} onClick={() => setRole(r)}>
                        <span className="us-radio" /><span><b>{roleInfo[r].label}</b><small>{roleInfo[r].text}</small></span>
                    </button>)}
                </div>
            </div>
            <div className="us-add-column">
                <span className="us-label">Password</span>
                <PasswordChoice setValue={setPassword} temporary={temporary} setTemporary={setTemporary} />
            </div>
        </div>
        <div className="us-add-foot">
            <button className="us-text-button" onClick={onClose}>Cancel</button>
            <button className="us-primary --small" disabled={!valid || busy} onClick={add}>{busy ? 'Adding…' : 'Add the user'}</button>
        </div>
    </section>;
};

export default AdminPage;
