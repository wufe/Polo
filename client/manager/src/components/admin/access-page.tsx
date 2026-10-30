import React, { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIRequestResult, unwrap } from '@polo/common/api/common';
import {
    capabilityText, IAccess, IApplicationAccess, retrieveAccessAPI, setApplicationAccessAPI, setGlobalAccessAPI, TRolesChange,
} from '@polo/common/api/users';
import { useMe } from '@polo/common/state/me';
import { IconAlertTriangle, IconCheck, IconFileText } from '../home/icons';
import { showToast, Toast } from '../home/toast';
import { Frame } from './frame';
import '../home/home.css';
import './admin.css';

const sources: Record<string, string> = {
    application    : 'set here',
    access         : 'from access (still read)',
    global         : 'from every application',
    public_sessions: 'from public_sessions (still read)',
    default        : 'default',
};
const roleText: Record<string, string> = { anonymous: 'Visitors who did not sign in', viewer: 'Viewers', builder: 'Builders' };
// The capabilities of the notes visitors may never have: a note is signed by who wrote it
const signed = ['write_notes', 'reply_notes', 'resolve_notes', 'delete_notes'];
const short: Record<string, string> = {
    use: 'use', watch: 'watch', helper: 'helper', logs: 'logs', build: 'build',
    read_notes: 'read', write_notes: 'write', reply_notes: 'reply', resolve_notes: 'resolve', delete_notes: 'delete',
};

/**
 * AccessPage is /_polo_/admin/access (temporary, until its design): what each role may do with every
 * application, and with each. Polo writes the roles in the configuration files.
 */
export const AccessPage = () => {
    const { data: me } = useMe();
    const client = useQueryClient();
    const { data, error } = useQuery({ queryKey: ['access'], queryFn: () => unwrap(retrieveAccessAPI()), retry: false });
    useEffect(() => { document.title = 'Access · Polo'; }, []);
    const saved = (state: IAccess) => client.setQueryData(['access'], state);

    return <Frame title="Access" section="Administration" place="access" me={me}>
        <div className="ph-head">
            <div className="ph-head-text">
                <h1 className="ph-title">Access</h1>
                <span className="ad-sub">What each role may do with the applications. Admins may everything; visitors nothing, unless a role says so.</span>
            </div>
        </div>
        {error && <div className="ph-empty">The access could not be read: only admins see it.</div>}
        {data && <>
            <RolesCard title="Every application" subtitle="What each role may, unless an application says otherwise"
                file={data.global.file} access={data.global} capabilities={data.capabilities} roles={data.roles}
                save={change => setGlobalAccessAPI(change)} onSaved={saved} />
            {data.applications.map(app => <RolesCard key={app.name} title={app.name} file={app.file} access={app}
                capabilities={data.capabilities} roles={data.roles}
                save={change => setApplicationAccessAPI(app.name, change)} onSaved={saved} />)}
        </>}
        <Toast />
    </Frame>;
};

/** RolesCard is the grid of a level: a row per role, a column per capability, saved together */
const RolesCard = ({ title, subtitle, file, access, capabilities, roles, save, onSaved }: {
    title: string; subtitle?: string; file: string; access: IApplicationAccess; capabilities: string[]; roles: string[];
    save: (change: TRolesChange) => ReturnType<typeof setGlobalAccessAPI>; onSaved: (state: IAccess) => void;
}) => {
    // The changes not saved yet: a list sets the role, null gives it back to the level above
    const [changes, setChanges] = useState<TRolesChange>({});
    const [busy, setBusy] = useState(false);
    const dirty = Object.keys(changes).length > 0;
    const current = (role: string) => changes[role] === undefined ? access.roles[role].capabilities : changes[role] ?? [];
    const toggle = (role: string, capability: string) => {
        const list = current(role);
        const next = list.includes(capability) ? list.filter(c => c !== capability) : capabilities.filter(c => c === capability || list.includes(c));
        setChanges(c => ({ ...c, [role]: next }));
    };
    const submit = async () => {
        setBusy(true);
        const result = await save(changes);
        setBusy(false);
        if (result.result === APIRequestResult.SUCCEEDED) {
            setChanges({});
            onSaved(result.payload);
            showToast({ icon: IconCheck, color: '#8fc79c', text: `${title}: saved in ${file.split('/').pop()}` });
        } else {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: result.reason ? String(result.reason) : 'Not saved: Polo’s log says why.' });
        }
    };
    return <section className="ad-card">
        <div className="ad-card-head">
            <div className="ad-card-title">
                <h2>{title}</h2>
                {subtitle && <span className="ad-card-sub">{subtitle}</span>}
                {file && <span className="ad-file"><IconFileText className="icon" />{file}</span>}
            </div>
            <div className="ad-card-actions">
                {dirty && <button className="ad-btn" onClick={() => setChanges({})} disabled={busy}>Undo</button>}
                <button className="ad-btn --primary" onClick={submit} disabled={!dirty || busy}>{busy ? 'Saving…' : 'Save'}</button>
            </div>
        </div>
        {access.access && <div className="ad-hint">access: {access.access} is still read for visitors; saving them here replaces it in the file.</div>}
        <div className="ad-grid" style={{ gridTemplateColumns: `minmax(220px, 1.4fr) repeat(${capabilities.length}, minmax(52px, 1fr))` }}>
            <span className="ad-grid-head" />
            {capabilities.map(c => <span key={c} className="ad-grid-head" title={capabilityText[c]}>{short[c] ?? c}{c.endsWith('_notes') && <small>notes</small>}</span>)}
            <span className="ad-grid-role">admin<small>Everything, always</small></span>
            {capabilities.map(c => <span key={c} className="ad-grid-cell"><input type="checkbox" checked disabled /></span>)}
            {roles.map(role => {
                const changed = changes[role] !== undefined;
                const inherited = changes[role] === null;
                const own = changed ? !inherited : access.roles[role].set;
                // What an option of before still says (access, public_sessions) is written as it is
                const legacy = !changed && (access.roles[role].source === 'access' || access.roles[role].source === 'public_sessions');
                const source = changed ? (inherited ? 'given back to the level above' : 'changed, not saved') : sources[access.roles[role].source] ?? access.roles[role].source;
                return <React.Fragment key={role}>
                    <span className="ad-grid-role">{role}
                        <small>{roleText[role]} · <span className={changed ? '--changed' : ''}>{source}</span>
                            {own && <> · <button className="ad-link" onClick={() => setChanges(c => ({ ...c, [role]: null }))}
                                title="Give it back to the level above">Reset</button></>}
                            {legacy && <> · <button className="ad-link" onClick={() => setChanges(c => ({ ...c, [role]: access.roles[role].capabilities }))}
                                title={`Write what it says as roles.${role}, then Save`}>Write as roles</button></>}
                        </small>
                    </span>
                    {capabilities.map(c => {
                        const never = role === 'anonymous' && signed.includes(c);
                        return <span key={c} className="ad-grid-cell">
                            <input type="checkbox" checked={!never && current(role).includes(c)} disabled={never || busy}
                                title={never ? 'A note is signed by who wrote it: visitors cannot' : capabilityText[c]}
                                onChange={() => toggle(role, c)} aria-label={`${role} may ${c} in ${title}`} />
                        </span>;
                    })}
                </React.Fragment>;
            })}
        </div>
        {access.branches.length > 0 && <div className="ad-branches">
            <span className="ph-eyebrow">Branch rules say more (in the file)</span>
            {access.branches.map(b => <span key={b.test} className="ad-branch"><span className="mono">{b.test}</span>
                {b.access && <span>access: {b.access}</span>}
                {b.roles && Object.entries(b.roles).map(([role, caps]) => <span key={role}>{role}: [{caps.join(', ')}]</span>)}
            </span>)}
        </div>}
    </section>;
};

export default AccessPage;
