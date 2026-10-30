import React, { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIRequestResult, unwrap } from '@polo/common/api/common';
import { addKeyAPI, capabilityGroups, capabilityText, deleteKeyAPI, failure, IAPIKey, retrieveKeysAPI } from '@polo/common/api/users';
import { IconAlertTriangle, IconCheck, IconClipboard, IconKey } from '../home/icons';
import { rel } from '../home/model';

// What Claude Code needs from Polo's MCP server: the notes, their replies and their resolution
const forClaudeCode = ['read_notes', 'reply_notes', 'resolve_notes'];
const expiries = [{ days: 0, label: 'Never' }, { days: 30, label: '30 days' }, { days: 90, label: '90 days' }, { days: 365, label: 'A year' }];

/**
 * APIKeys is the user's API keys (temporary page, until the design): each acts as the user, restricted to
 * its capabilities (and maybe some applications); the key shows once, when made.
 */
export const APIKeys = () => {
    const client = useQueryClient();
    const { data } = useQuery({ queryKey: ['api-keys'], queryFn: () => unwrap(retrieveKeysAPI()), retry: false });
    const [made, setMade] = useState<IAPIKey | null>(null);
    const refresh = () => client.invalidateQueries({ queryKey: ['api-keys'] });
    if (!data) return null;
    return <section className="ad-section">
        <h2 className="ph-eyebrow">API keys</h2>
        <p className="ad-text">For machines: a coding agent reading the review notes through Polo’s MCP server, a script. A key acts as you,
            restricted to what you give it: it may what your role may, and what the key says, both. It goes as
            <span className="mono"> Authorization: Bearer polo_…</span>, and ends when you revoke it, when it expires, or with your account.</p>
        {made?.key && <MadeKey made={made} onClose={() => setMade(null)} />}
        <NewKey givable={data.capabilities} applications={data.applications} onMade={key => { setMade(key); refresh(); }} />
        {data.keys.length > 0 && <div className="ad-table" role="table">
            {data.keys.map(key => <KeyRow key={key.id} apiKey={key} onRevoked={refresh} />)}
        </div>}
    </section>;
};

const MadeKey = ({ made, onClose }: { made: IAPIKey; onClose: () => void }) => {
    const [copied, setCopied] = useState<string | null>(null);
    const command = `claude mcp add --transport http polo ${location.origin}/_polo_/mcp --header "Authorization: Bearer ${made.key}"`;
    const copy = (what: string, text: string) => navigator.clipboard?.writeText(text).then(() => setCopied(what));
    return <div className="ad-made">
        <span className="ad-message --ok"><IconCheck className="icon" />“{made.name}” is made. Copy the key now: Polo keeps its hash only, it never shows it again.</span>
        <div className="ad-secret"><code>{made.key}</code>
            <button className="ad-btn" onClick={() => copy('key', made.key!)}><IconClipboard className="icon" />{copied === 'key' ? 'Copied' : 'Copy'}</button></div>
        {forClaudeCode.every(c => made.capabilities.includes(c)) && <>
            <span className="ad-text">For Claude Code:</span>
            <div className="ad-secret"><code>{command}</code>
                <button className="ad-btn" onClick={() => copy('command', command)}><IconClipboard className="icon" />{copied === 'command' ? 'Copied' : 'Copy'}</button></div>
        </>}
        <div><button className="ad-btn" onClick={onClose}>Done</button></div>
    </div>;
};

const NewKey = ({ givable, applications, onMade }: { givable: string[]; applications: string[]; onMade: (key: IAPIKey) => void }) => {
    const [name, setName] = useState('');
    const [chosen, setChosen] = useState<Set<string>>(() => new Set(forClaudeCode.filter(c => givable.includes(c))));
    const [only, setOnly] = useState<Set<string>>(new Set());
    const [expiry, setExpiry] = useState(0);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const toggle = (set: Set<string>, value: string) => { const next = new Set(set); if (!next.delete(value)) next.add(value); return next; };
    const submit = async (e: React.FormEvent) => {
        e.preventDefault();
        setBusy(true);
        setError(null);
        const result = await addKeyAPI({ name: name.trim(), capabilities: [...chosen], applications: [...only], expiresInDays: expiry });
        setBusy(false);
        if (result.result === APIRequestResult.SUCCEEDED) {
            setName('');
            onMade(result.payload);
        } else {
            setError(failure(result.reason));
        }
    };
    return <form className="ad-keyform" onSubmit={submit}>
        <div className="ad-keyform-row">
            <label className="ad-field --grow"><span className="ph-eyebrow">Name</span>
                <input className="ad-input" value={name} onChange={e => setName(e.target.value)} placeholder="Claude Code on my laptop" /></label>
            <label className="ad-field"><span className="ph-eyebrow">Expires</span>
                <select className="ad-select" value={expiry} onChange={e => setExpiry(Number(e.target.value))}>
                    {expiries.map(x => <option key={x.days} value={x.days}>{x.label}</option>)}
                </select></label>
        </div>
        <div className="ad-caps">
            {capabilityGroups.map(group => <div key={group.title} className="ad-capgroup">
                <span className="ph-eyebrow">{group.title}</span>
                {group.capabilities.map(c => <label key={c} className={`ad-check ${givable.includes(c) ? '' : '--off'}`}
                    title={givable.includes(c) ? undefined : 'Your role does not have it'}>
                    <input type="checkbox" checked={chosen.has(c)} disabled={!givable.includes(c)} onChange={() => setChosen(s => toggle(s, c))} />
                    <span>{capabilityText[c]} <span className="mono">{c}</span></span>
                </label>)}
            </div>)}
        </div>
        <div className="ad-capgroup">
            <span className="ph-eyebrow">Applications</span>
            <div className="ad-chips">
                <button type="button" className={`ph-chip ${only.size === 0 ? '--on' : ''}`} onClick={() => setOnly(new Set())}>All of them</button>
                {applications.map(a => <button type="button" key={a} className={`ph-chip ${only.has(a) ? '--on' : ''}`} onClick={() => setOnly(s => toggle(s, a))}>{a}</button>)}
            </div>
        </div>
        {error && <span role="alert" className="ad-message --error"><IconAlertTriangle className="icon" />{error}</span>}
        <div><button className="ad-btn --primary" type="submit" disabled={busy || !name.trim() || chosen.size === 0}><IconKey className="icon" />Make the key</button></div>
    </form>;
};

const KeyRow = ({ apiKey, onRevoked }: { apiKey: IAPIKey; onRevoked: () => void }) => {
    const [asking, setAsking] = useState(false);
    const ago = (iso: string) => rel((Date.now() - Date.parse(iso)) / 3600e3);
    const expired = apiKey.expiresAt !== null && Date.parse(apiKey.expiresAt) < Date.now();
    return <div className="ad-keyrow" role="row">
        <div className="ad-keyrow-main">
            <span className="ad-name">{apiKey.name}<span className="ad-tag mono">{apiKey.prefix}…</span>{expired && <span className="ad-tag">expired</span>}</span>
            <span className="ad-keycaps">{apiKey.capabilities.join(' · ')}</span>
            <span className="ad-when">
                {apiKey.applications.length ? apiKey.applications.join(', ') : 'every application'} · made {ago(apiKey.createdAt)}
                · {apiKey.lastUsedAt ? `used ${ago(apiKey.lastUsedAt)}` : 'never used'}
                {apiKey.expiresAt && !expired ? ` · expires ${new Date(apiKey.expiresAt).toLocaleDateString()}` : ''}
            </span>
        </div>
        <button className={`ad-link ${asking ? '--danger' : ''}`} onClick={async () => {
            if (!asking) { setAsking(true); setTimeout(() => setAsking(false), 4000); return; }
            await deleteKeyAPI(apiKey.id);
            onRevoked();
        }}>{asking ? 'Revoke it' : 'Revoke'}</button>
    </div>;
};
