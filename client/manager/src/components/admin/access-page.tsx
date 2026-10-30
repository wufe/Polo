import React, { useEffect, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIRequestResult, unwrap } from '@polo/common/api/common';
import { IAccess, IApplicationAccess, retrieveAccessAPI, setApplicationAccessAPI, setGlobalAccessAPI, TRolesChange } from '@polo/common/api/users';
import { useMe } from '@polo/common/state/me';
import {
    IconAlertTriangle, IconAppWindow, IconArrowBackUp, IconArrowDownRight, IconCheck, IconDeviceFloppy, IconFileText, IconGitBranch,
    IconInfoCircle, IconLock, IconMessage, IconMinus, IconSearch, IconStack2, TIcon,
} from '../home/icons';
import { showToast, Toast } from '../home/toast';
import { Frame } from './frame';
import '../home/home.css';
import './admin.css';
import './applications/applications.css';
import './access.css';

type TRole = 'anonymous' | 'viewer' | 'builder';
const roles: { key: TRole | 'admin'; label: string; color: string; words: string }[] = [
    { key: 'anonymous', label: 'Anonymous', color: '#8b828b', words: 'Visitors who didn’t sign in' },
    { key: 'viewer', label: 'Viewer', color: '#bbb4bb', words: 'Viewers' },
    { key: 'builder', label: 'Builder', color: '#8fb4c9', words: 'Builders' },
    { key: 'admin', label: 'Admin', color: '#e09a9a', words: 'Admins' },
];
const configurable: TRole[] = ['anonymous', 'viewer', 'builder'];

/** The capabilities, as rows: their name, what they let do, and how a sentence says it */
const groups: { label: string; icon: TIcon; rows: { key: string; label: string; text: string; verb: string }[] }[] = [
    { label: 'Sessions', icon: IconGitBranch, rows: [
        { key: 'use', label: 'Open', text: 'Use the application running in a session.', verb: 'open the sessions' },
        { key: 'watch', label: 'Watch', text: 'Follow a session while it starts: its build page, build log and health check.', verb: 'watch them start' },
        { key: 'helper', label: 'Helper', text: 'Get the helper on the pages of a session.', verb: 'get the helper' },
        { key: 'logs', label: 'Logs', text: 'Read the output of the application’s own server, next to the build log.', verb: 'read the application’s logs' },
        { key: 'build', label: 'Build', text: 'Start, stop and switch sessions, and fetch the repository.', verb: 'start and stop sessions' },
    ] },
    { label: 'Review notes', icon: IconMessage, rows: [
        { key: 'read_notes', label: 'Read', text: 'See the notes left on the pages.', verb: 'see the review notes' },
        { key: 'write_notes', label: 'Write', text: 'Leave new notes.', verb: 'leave notes' },
        { key: 'reply_notes', label: 'Reply', text: 'Answer a note.', verb: 'reply to them' },
        { key: 'resolve_notes', label: 'Resolve', text: 'Resolve a note, or open it again.', verb: 'resolve them' },
        { key: 'delete_notes', label: 'Delete', text: 'Delete a note.', verb: 'delete them' },
    ] },
];
const order = groups.flatMap(g => g.rows.map(r => r.key));
const verbs = Object.fromEntries(groups.flatMap(g => g.rows.map(r => [r.key, r.verb])));
// A note is signed by who wrote it: visitors never act on them, and acting needs reading
const noteActs = ['write_notes', 'reply_notes', 'resolve_notes', 'delete_notes'];
const locked = (role: string, capability: string) => role === 'anonymous' && noteActs.includes(capability);

const list = (items: string[]) => items.length <= 1 ? items.join('') : `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
const sameSet = (a: string[], b: string[]) => a.length === b.length && a.every(x => b.includes(x));
const shortFile = (file: string) => file ? (file.split('/').length > 3 ? '…/' : '') + file.split('/').slice(-3).join('/') : '';
const who = (role: string, members: IAccess['members']) => {
    if (role === 'anonymous') return 'Didn’t sign in';
    const { people = 0, tokens = 0 } = members?.[role] ?? {};
    const parts = [people && `${people} ${people === 1 ? 'person' : 'people'}`, tokens && `${tokens} token${tokens === 1 ? '' : 's'}`].filter(Boolean);
    return parts.length ? parts.join(' · ') : 'Nobody yet';
};

/** The draft: per level ('' is every application), what changes for each role (a list sets it there, null inherits) */
type TDraft = Record<string, TRolesChange>;

/** Access works out what the page shows from what Polo says and the draft */
class Access {
    constructor(private data: IAccess, private draft: TDraft) {}

    level(scope: string): IApplicationAccess | undefined {
        return scope === '' ? this.data.global : this.data.applications.find(a => a.name === scope);
    }
    /** legacy: the level still reads the role from an option of before (an application's access, public_sessions) */
    legacy(scope: string, role: TRole) {
        const source = this.level(scope)?.roles[role]?.source;
        return (scope === '' ? source === 'public_sessions' : source === 'access') ? source! : '';
    }
    /** savedOwn: the level says it itself, in roles or, still, in access */
    savedOwn(scope: string, role: TRole) {
        const saved = this.level(scope)?.roles[role];
        return !!saved && (saved.set || (scope !== '' && saved.source === 'access'));
    }
    own(scope: string, role: TRole) {
        if (scope === '') return true;
        const change = this.draft[scope]?.[role];
        return change === undefined ? this.savedOwn(scope, role) : change !== null;
    }
    saved(scope: string, role: TRole) {
        return this.level(scope)?.roles[role]?.capabilities ?? [];
    }
    effective(scope: string, role: TRole): string[] {
        const change = this.draft[scope]?.[role];
        if (Array.isArray(change)) return change;
        if (scope === '') return this.saved('', role);
        if (change === null || !this.savedOwn(scope, role)) return this.effective('', role);
        return this.saved(scope, role);
    }
    /**
     * changes are the draft's of a level that change something: other capabilities, an application's
     * role getting rules of its own (or inheriting again), a legacy role written as roles
     */
    changes(scope: string): TRolesChange {
        const changes: TRolesChange = {};
        for (const [role, change] of Object.entries(this.draft[scope] ?? {}) as [TRole, string[] | null][]) {
            const level = this.level(scope)?.roles[role];
            const differs = change === null
                ? this.savedOwn(scope, role)
                : !sameSet(change, level?.capabilities ?? []) || (scope === '' ? !!this.legacy('', role) : !level?.set);
            if (differs) changes[role] = change;
        }
        return changes;
    }
    get scopes() {
        return Object.keys(this.draft).filter(scope => Object.keys(this.changes(scope)).length > 0);
    }
}

/**
 * AccessPage is /_polo_/admin/access/:name (design: Polo Admin Access): what each role may do with every
 * application and with each, a draft until it is saved; Polo writes the roles in the configuration files
 * and takes them at once (every application's) or within 2 seconds (an application's)
 */
export const AccessPage = () => {
    const { data: me } = useMe();
    const { name } = useParams();
    const navigate = useNavigate();
    const client = useQueryClient();
    const { data, error } = useQuery({ queryKey: ['access'], queryFn: () => unwrap(retrieveAccessAPI()), retry: false });
    const [draft, setDraft] = useState<TDraft>({});
    const [query, setQuery] = useState('');
    const [busy, setBusy] = useState(false);
    useEffect(() => { document.title = 'Access · Polo'; }, []);
    const scope = name && data?.applications.some(a => a.name === name) ? name : '';
    const go = (to: string) => navigate(to ? `/_polo_/admin/access/${encodeURIComponent(to)}` : '/_polo_/admin/access');

    if (!data) {
        return <Frame title="Access" section="Administration" place="access" me={me}>
            {error && <div className="ph-empty">The access could not be read: only admins see it.</div>}
        </Frame>;
    }
    const access = new Access(data, draft);
    const isApp = scope !== '';
    const level = access.level(scope)!;
    const change = (role: TRole, next: string[] | null) => setDraft(d => ({ ...d, [scope]: { ...d[scope], [role]: next } }));
    const toggle = (role: TRole, capability: string) => {
        const current = new Set(access.effective(scope, role));
        if (current.has(capability)) {
            current.delete(capability);
            if (capability === 'read_notes') noteActs.forEach(c => current.delete(c));
        } else {
            current.add(capability);
            if (noteActs.includes(capability)) current.add('read_notes');
        }
        change(role, order.filter(c => current.has(c)));
    };

    const q = query.trim().toLowerCase();
    const applications = data.applications.filter(a => !q || a.name.toLowerCase().includes(q));
    const roleLabel = (role: string) => roles.find(r => r.key === role)!.label.toLowerCase();
    const ownRoles = (app: string) => configurable.filter(role => access.own(app, role));
    const changed = (s: string) => access.scopes.includes(s);
    const count = access.scopes.reduce((n, s) => n + Object.keys(access.changes(s)).length, 0);

    const warnings: string[] = [];
    for (const capability of order) {
        configurable.forEach((low, i) => configurable.slice(i + 1).forEach(high => {
            if (!locked(low, capability) && access.effective(scope, low).includes(capability) && !access.effective(scope, high).includes(capability)) {
                warnings.push(`${roles.find(r => r.key === high)!.words} can’t ${verbs[capability]}, but ${roles.find(r => r.key === low)!.words.toLowerCase()} can.`);
            }
        }));
    }
    const words = configurable.map(role => {
        const may = access.effective(scope, role);
        const keys = order.filter(c => !locked(role, c) && !(noteActs.includes(c) && !may.includes('read_notes')));
        const can = keys.filter(c => may.includes(c)).map(c => verbs[c]);
        const cannot = keys.filter(c => !may.includes(c)).map(c => verbs[c]);
        const r = roles.find(x => x.key === role)!;
        return {
            ...r,
            text: can.length ? `${r.words} can ${list(can)}.${cannot.length ? ` They can’t ${list(cannot)}.` : ''}` : `${r.words} can’t do anything here: they’re asked to sign in.`,
        };
    });

    const save = async () => {
        setBusy(true);
        const files = new Set<string>();
        let state: IAccess | undefined;
        // Every application first: the applications that inherit take it at once
        for (const s of [...access.scopes].sort((a, b) => a === '' ? -1 : b === '' ? 1 : 0)) {
            const result = s === '' ? await setGlobalAccessAPI(access.changes(s)) : await setApplicationAccessAPI(s, access.changes(s));
            if (result.result !== APIRequestResult.SUCCEEDED) {
                showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: `${s || 'Every application'}: not saved. ${result.reason ? String(result.reason) : 'Polo’s log says why.'}` });
                break;
            }
            state = result.payload;
            files.add((access.level(s)?.file ?? '').split('/').pop()!);
            setDraft(d => {
                const next = { ...d };
                delete next[s];
                return next;
            });
        }
        setBusy(false);
        if (state) {
            client.setQueryData(['access'], state);
            showToast({ icon: IconCheck, color: '#8fc79c', text: `Saved ${[...files].join(' and ')}` });
        }
    };

    return <Frame title="Access" section="Administration" place="access" me={me} flush>
        <div className="ap-page">
            <aside className="ac-scopes">
                <label className="ac-search">
                    <IconSearch className="icon" />
                    <input value={query} onChange={e => setQuery(e.target.value)} placeholder="Find an application" spellCheck={false} />
                </label>
                <div className="ac-scope-list">
                    <Scope icon={IconStack2} name="Every application" sub="The rules every application starts from" active={!isApp}
                        changed={changed('')} onClick={() => go('')} />
                    {applications.length > 0 && <span className="ac-scope-head">Applications</span>}
                    {applications.map(app => {
                        const own = ownRoles(app.name);
                        const differ = own.filter(role => !sameSet(access.effective(app.name, role), access.effective('', role)));
                        const sub = !own.length ? 'Same as every application' : differ.length ? `Own rules for ${list(own.map(roleLabel))}` : 'Set here, same as every application';
                        return <Scope key={app.name} icon={IconAppWindow} name={app.name} sub={sub} quiet={!own.length} active={scope === app.name}
                            dots={own.map(role => ({ color: roles.find(r => r.key === role)!.color, title: role }))}
                            changed={changed(app.name)} onClick={() => go(app.name)} />;
                    })}
                    {q && !applications.length && <span className="ac-scope-none">No application is called like that.</span>}
                </div>
            </aside>
            <main className="ap-main">
                <div className="ac-inner">
                    <div className="ap-head">
                        <div className="ap-eyebrow-row">
                            <span className="ph-eyebrow">{isApp ? 'Application' : 'Defaults'}</span>
                            {level.file && <span className="ap-file-chip" title={level.file}><IconFileText className="icon" />{shortFile(level.file)}</span>}
                        </div>
                        <h1 className="ap-title">{isApp ? scope : 'Every application'}</h1>
                        <span className="ac-sub">{isApp
                            ? 'A role inherits from every application until it gets its own rules here.'
                            : 'What each role may do, unless an application says otherwise. Admins may everything.'}</span>
                    </div>
                    {!isApp && !level.file && <div className="ap-issues">
                        <div className="ap-issue --info"><IconInfoCircle className="icon" />
                            <span>No configuration file has a global section: add one to change what every application allows.</span></div>
                    </div>}

                    <div className="ac-matrix" role="table" aria-label={`What each role may do with ${isApp ? scope : 'every application'}`}>
                        <div className="ac-row --head" role="row">
                            <span className="ac-corner">Permission</span>
                            {roles.map(r => {
                                const role = r.key as TRole;
                                const own = isApp && r.key !== 'admin' && access.own(scope, role);
                                const legacy = r.key !== 'admin' && !(draft[scope]?.[role] !== undefined) ? access.legacy(scope, role) : '';
                                return <div key={r.key} className={`ac-col ${own ? '--own' : ''}`} role="columnheader">
                                    <span className="ac-col-name"><span className="ac-dot" style={{ background: r.color }} />{r.label}</span>
                                    <span className="ac-col-who">{who(r.key, data.members)}</span>
                                    {r.key === 'admin' && <span className="ac-always"><IconLock className="icon" />Always</span>}
                                    {legacy && <span className="ac-chip --own">
                                        <button type="button" className="ac-legacy" onClick={() => change(role, access.effective(scope, role))}
                                            title={`Still read from ${legacy === 'access' ? `access: ${level.access}` : 'public_sessions'}: a click writes it as roles.anonymous`}>
                                            {legacy === 'access' ? `access: ${level.access}` : 'public_sessions'}</button>
                                        {isApp && <button type="button" className="ac-reset" onClick={() => change(role, null)} title="Inherit from every application again">
                                            <IconArrowBackUp className="icon" /></button>}
                                    </span>}
                                    {!legacy && isApp && r.key !== 'admin' && (own
                                        ? <span className="ac-chip --own">Set here
                                            <button type="button" className="ac-reset" onClick={() => change(role, null)} title="Inherit from every application again">
                                                <IconArrowBackUp className="icon" /></button></span>
                                        : <button type="button" className="ac-chip --inherit" onClick={() => change(role, access.effective('', role))}
                                            title="Give this role its own rules for this application"><IconArrowDownRight className="icon" />Inherited</button>)}
                                </div>;
                            })}
                        </div>
                        {groups.map(group => <React.Fragment key={group.label}>
                            <div className="ac-row --group" role="row">
                                <span className="ac-group"><group.icon className="icon" />{group.label}</span>
                                {roles.map(r => <span key={r.key} className={`ac-cell ${isApp && r.key !== 'admin' && access.own(scope, r.key as TRole) ? '--own' : ''}`} />)}
                            </div>
                            {group.rows.map(row => <div key={row.key} className="ac-row" role="row">
                                <div className="ac-what" role="rowheader">
                                    <span className="ac-what-name">{row.label}<span className="mono">{row.key}</span></span>
                                    <span className="ac-what-text">{row.text}</span>
                                </div>
                                {roles.map(r => {
                                    const role = r.key as TRole;
                                    const own = !isApp || (r.key !== 'admin' && access.own(scope, role));
                                    if (r.key === 'admin') {
                                        return <span key={r.key} className="ac-cell" role="cell">
                                            <span className="ac-box --fixed" title="Admins may everything, always"><IconCheck className="icon" /></span></span>;
                                    }
                                    if (locked(role, row.key)) {
                                        return <span key={r.key} className={`ac-cell ${isApp && own ? '--own' : ''}`} role="cell">
                                            <span className="ac-box --locked" title="Visitors have no name to sign a note with"><IconMinus className="icon" /></span></span>;
                                    }
                                    const on = access.effective(scope, role).includes(row.key);
                                    const drafted = draft[scope]?.[role] !== undefined;
                                    const before = access.saved(scope, role).includes(row.key);
                                    return <span key={r.key} className={`ac-cell ${isApp && own ? '--own' : ''}`} role="cell">
                                        <button type="button" role="checkbox" aria-checked={on} disabled={busy}
                                            className={`ac-toggle ${on ? '--on' : ''} ${own ? '' : '--inherited'}`}
                                            title={`${r.label}: ${on ? 'may' : 'may not'} ${row.label.toLowerCase()}${own ? '' : ' · from every application; a click gives this role its own rules here'}`}
                                            onClick={() => toggle(role, row.key)}>
                                            <span className="ac-box">{on && <IconCheck className="icon" />}</span>
                                            {drafted && on !== before && <span className="ac-changed" />}
                                        </button>
                                    </span>;
                                })}
                            </div>)}
                        </React.Fragment>)}
                        <div className="ac-legend">
                            <span><span className="ac-box --sample --on"><IconCheck className="icon" /></span>Allowed</span>
                            <span><span className="ac-box --sample" />Not allowed</span>
                            {isApp && <>
                                <span><span className="ac-box --sample --on --inherited"><IconCheck className="icon" /></span>Inherited, allowed</span>
                                <span><span className="ac-box --sample --inherited" />Inherited, not allowed</span>
                            </>}
                            <span><span className="ac-box --locked"><IconMinus className="icon" /></span>Can’t be changed</span>
                        </div>
                    </div>

                    {level.branches.length > 0 && <div className="ac-branches">
                        <span className="ph-eyebrow">Branch rules say more, in the file</span>
                        {level.branches.map(b => <span key={b.test} className="ac-branch"><span className="mono">{b.test}</span>
                            {b.access && <span>access: {b.access}</span>}
                            {b.roles && Object.entries(b.roles).map(([role, capabilities]) => <span key={role}>{role}: [{capabilities.join(', ')}]</span>)}
                        </span>)}
                    </div>}

                    {warnings.length > 0 && <div className="ac-warnings">
                        {warnings.map(text => <div key={text} className="ac-warning"><IconAlertTriangle className="icon" /><span>{text}</span></div>)}
                    </div>}

                    <section className="ac-words">
                        <span className="ph-eyebrow">{isApp ? `On ${scope}, in short` : 'In short'}</span>
                        <div className="ac-word-list">
                            {words.map(w => <div key={w.key} className="ac-word">
                                <span className="ac-col-name"><span className="ac-dot" style={{ background: w.color }} />{w.label}</span>
                                <span>{w.text}</span>
                            </div>)}
                        </div>
                    </section>
                </div>
            </main>
        </div>
        {count > 0 && <div className="ap-savebar">
            <span className="ap-changed" />
            <span className="ap-savebar-text">
                <span>{count} unsaved change{count === 1 ? '' : 's'}</span>
                <span className="ac-where">On {list(access.scopes.map(s => s || 'every application'))}</span>
            </span>
            <button type="button" className="ap-discard" onClick={() => setDraft({})} disabled={busy}>Discard</button>
            <button type="button" className="ap-save" onClick={save} disabled={busy}>{busy ? 'Saving…' : 'Save'}<IconDeviceFloppy className="icon" /></button>
        </div>}
        <Toast />
    </Frame>;
};

/** Scope is an item of the list: every application, or one */
const Scope = ({ icon: Icon, name, sub, quiet, dots = [], active, changed, onClick }: {
    icon: TIcon; name: string; sub: string; quiet?: boolean; dots?: { color: string; title: string }[]; active: boolean; changed: boolean; onClick: () => void;
}) =>
    <button type="button" className={`ac-scope ${active ? '--active' : ''}`} onClick={onClick} aria-current={active ? 'page' : undefined}>
        <Icon className="icon" />
        <span className="ac-scope-text">
            <span className="ac-scope-name">{name}</span>
            <span className={`ac-scope-sub ${quiet ? '--quiet' : ''}`}>
                {dots.map(d => <span key={d.title} className="ac-dot --small" style={{ background: d.color }} title={d.title} />)}
                <span>{sub}</span>
            </span>
        </span>
        {changed && <span className="ap-changed" title="Unsaved changes" />}
    </button>;

export default AccessPage;
