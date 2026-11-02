import React, { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIRequestResult, unwrap } from '@polo/common/api/common';
import { addKeyAPI, capabilityGroups, capabilityText, deleteKeyAPI, failure, IAPIKey, IAPIKeys, retrieveKeysAPI, revealKeyAPI } from '@polo/common/api/users';
import { useMe } from '@polo/common/state/me';
import { IconAlertTriangle, IconCheck, IconClipboard, IconEye, IconEyeOff, IconKey } from '../home/icons';
import { rel } from '../home/model';

// What Claude Code needs from Polo's MCP server: the notes, their replies and their resolution
const forClaudeCode = ['read_notes', 'reply_notes', 'resolve_notes'];
const expiries = [{ days: 0, label: 'Never' }, { days: 30, label: '30 days' }, { days: 90, label: '90 days' }, { days: 365, label: 'A year' }];

/** reveal is a key itself, asked to Polo once a page: the key, or why Polo does not show it */
type TReveal = (key: IAPIKey) => Promise<{ key?: string; error?: string }>;

const expired = (key: IAPIKey) => key.expiresAt !== null && Date.parse(key.expiresAt) < Date.now();
/** masked is a key as the page shows it until asked: its beginning */
const masked = (key: IAPIKey) => `${key.prefix}${'•'.repeat(16)}`;

/** useCopy copies a text (or what a promise gives: nothing for null) and tells which copy it was, a moment */
const useCopy = () => {
    const [copied, setCopied] = useState<string | null>(null);
    const [failed, setFailed] = useState<string | null>(null);
    const copy = async (what: string, text: string | Promise<string | null>) => {
        setFailed(null);
        const value = await text;
        if (value === null) return;
        try {
            await navigator.clipboard.writeText(value);
            setCopied(what);
            setTimeout(() => setCopied(c => c === what ? null : c), 2000);
        } catch {
            setFailed(what);
        }
    };
    return { copied, failed, copy };
};

/**
 * APIKeys is the user's API keys (temporary page, until the design): each acts as the user, restricted to
 * its capabilities (and maybe some applications); Polo shows a key again when asked. Then how a coding agent
 * reaches the MCP server with one.
 */
export const APIKeys = () => {
    const client = useQueryClient();
    const { data } = useQuery({ queryKey: ['api-keys'], queryFn: () => unwrap(retrieveKeysAPI()), retry: false });
    const [made, setMade] = useState<IAPIKey | null>(null);
    const [values, setValues] = useState<Record<string, string>>({});
    const [chosen, setChosen] = useState<string | null>(null);
    const refresh = () => client.invalidateQueries({ queryKey: ['api-keys'] });
    const reveal: TReveal = async key => {
        if (values[key.id]) return { key: values[key.id] };
        const result = await revealKeyAPI(key.id);
        if (result.result !== APIRequestResult.SUCCEEDED) return { error: failure(result.reason) };
        setValues(v => ({ ...v, [key.id]: result.payload.key }));
        return { key: result.payload.key };
    };
    if (!data) return null;
    return <>
        <section className="ad-section">
            <h2 className="ph-eyebrow">API keys</h2>
            <p className="ad-text">For machines: a coding agent reading the review notes through Polo’s MCP server, a script. A key acts as you,
                restricted to what you give it: it may what your role may, and what the key says, both. It goes as
                <span className="mono"> Authorization: Bearer polo_…</span>, and ends when you revoke it, when it expires, or with your account.</p>
            {made?.key && <MadeKey made={made} onClose={() => setMade(null)} />}
            <NewKey givable={data.capabilities} applications={data.applications} onMade={key => {
                setMade(key);
                setValues(v => ({ ...v, [key.id]: key.key! }));
                if (forClaudeCode.every(c => key.capabilities.includes(c))) setChosen(key.id);
                refresh();
            }} />
            {data.keys.length > 0 && <div className="ad-table" role="table">
                {data.keys.map(key => <KeyRow key={key.id} apiKey={key} value={values[key.id]} reveal={reveal} onRevoked={refresh} />)}
            </div>}
        </section>
        <MCPServer data={data} values={values} reveal={reveal} chosen={chosen} onChoose={setChosen} />
    </>;
};

const MadeKey = ({ made, onClose }: { made: IAPIKey; onClose: () => void }) => {
    const { copied, copy } = useCopy();
    return <div className="ad-made">
        <span className="ad-message --ok"><IconCheck className="icon" />“{made.name}” is made. Polo shows it again in the list, with Show.</span>
        <div className="ad-secret"><code>{made.key}</code>
            <button className="ad-btn" onClick={() => copy('key', made.key!)}><IconClipboard className="icon" />{copied === 'key' ? 'Copied' : 'Copy'}</button></div>
        {forClaudeCode.every(c => made.capabilities.includes(c)) && <span className="ad-text">Its Claude Code command is under MCP server, below.</span>}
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

const KeyRow = ({ apiKey, value, reveal, onRevoked }: { apiKey: IAPIKey; value?: string; reveal: TReveal; onRevoked: () => void }) => {
    const [asking, setAsking] = useState(false);
    const [visible, setVisible] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const { copied, failed, copy } = useCopy();
    const ago = (iso: string) => rel((Date.now() - Date.parse(iso)) / 3600e3);
    const ask = async () => {
        const result = await reveal(apiKey);
        setError(result.error ?? null);
        return result.key ?? null;
    };
    const show = async () => {
        if (visible) { setVisible(false); return; }
        if (await ask() !== null) setVisible(true);
    };
    return <div className="ad-keyrow" role="row">
        <div className="ad-keyrow-main">
            <span className="ad-name">{apiKey.name}<span className="ad-tag mono">{apiKey.prefix}…</span>
                {expired(apiKey) && <span className="ad-tag">expired</span>}
                {!apiKey.kept && <span className="ad-tag" title="Made before Polo kept the keys: make another to see it here">hash only</span>}</span>
            <span className="ad-keycaps">{apiKey.capabilities.join(' · ')}</span>
            <span className="ad-when">
                {apiKey.applications.length ? apiKey.applications.join(', ') : 'every application'} · made {ago(apiKey.createdAt)}
                {' · '}{apiKey.lastUsedAt ? `used ${ago(apiKey.lastUsedAt)}` : 'never used'}
                {apiKey.expiresAt && !expired(apiKey) ? ` · expires ${new Date(apiKey.expiresAt).toLocaleDateString()}` : ''}
            </span>
        </div>
        <div className="ad-keyrow-actions">
            {apiKey.kept && <>
                <button className="ad-link" onClick={show} aria-expanded={visible}>{visible ? 'Hide' : 'Show'}</button>
                <button className="ad-link" onClick={() => copy('key', ask())}>{copied === 'key' ? 'Copied' : 'Copy'}</button>
            </>}
            <button className={`ad-link ${asking ? '--danger' : ''}`} onClick={async () => {
                if (!asking) { setAsking(true); setTimeout(() => setAsking(false), 4000); return; }
                await deleteKeyAPI(apiKey.id);
                onRevoked();
            }}>{asking ? 'Revoke it' : 'Revoke'}</button>
        </div>
        {visible && value && <div className="ad-secret"><code>{value}</code></div>}
        {failed === 'key' && <span role="alert" className="ad-message --error"><IconAlertTriangle className="icon" />The browser did not let Polo copy it: Show it, and copy it from there.</span>}
        {error && <span role="alert" className="ad-message --error"><IconAlertTriangle className="icon" />{error}</span>}
    </div>;
};

/**
 * MCPServer is how a coding agent reaches Polo's MCP server: what any client needs, then Claude Code's command
 * and the JSON of the other clients, with one of the user's keys (masked until shown, whole when copied)
 */
const MCPServer = ({ data, values, reveal, chosen, onChoose }: {
    data: IAPIKeys; values: Record<string, string>; reveal: TReveal; chosen: string | null; onChoose: (id: string) => void;
}) => {
    const { data: me } = useMe();
    const navigate = useNavigate();
    const [scope, setScope] = useState<'local' | 'user'>('local');
    const [visible, setVisible] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const { copied, failed, copy } = useCopy();
    const endpoint = `${location.origin}/_polo_/mcp`;
    const usable = data.keys.filter(k => k.kept && !expired(k));
    const key = usable.find(k => k.id === chosen)
        ?? usable.find(k => forClaudeCode.every(c => k.capabilities.includes(c))) ?? usable[0];
    const missing = key ? forClaudeCode.filter(c => !key.capabilities.includes(c)) : [];
    const bearer = !key ? '<an API key>' : visible && values[key.id] ? values[key.id] : masked(key);
    const command = (value: string) =>
        `claude mcp add --transport http${scope === 'user' ? ' --scope user' : ''} polo ${endpoint} --header "Authorization: Bearer ${value}"`;
    const json = (value: string) => JSON.stringify({ mcpServers: { polo: { type: 'http', url: endpoint, headers: { Authorization: `Bearer ${value}` } } } }, null, 2);
    const ask = async () => {
        if (!key) return null;
        const result = await reveal(key);
        setError(result.error ?? null);
        return result.key ?? null;
    };
    const show = async () => {
        if (visible) { setVisible(false); return; }
        if (await ask() !== null) setVisible(true);
    };
    const copyWith = (what: string, text: (value: string) => string) => copy(what, ask().then(value => value === null ? null : text(value)));

    return <section className="ad-section">
        <h2 className="ph-eyebrow">MCP server</h2>
        <p className="ad-text">Coding agents read the review notes left on the sessions’ pages, reply to them and resolve them through it, with one of your API keys.</p>
        {!data.mcp && <div className="ph-notice ad-notice">
            <IconAlertTriangle className="icon" />
            <span>This Polo does not serve it: <span className="mono">global.mcp.enabled</span> is off. Turn on MCP server in Server, then restart Polo.</span>
            {me?.role === 'admin' && <button className="ad-link" onClick={() => navigate('/_polo_/admin/server')}>Open Server</button>}
        </div>}
        <dl className="ad-facts">
            <dt>Endpoint</dt>
            <dd><span className="mono">{endpoint}</span>
                <button className="ad-link" onClick={() => copy('endpoint', endpoint)}>{copied === 'endpoint' ? 'Copied' : 'Copy'}</button></dd>
            <dt>Transport</dt>
            <dd>Streamable HTTP (<span className="mono">"type": "http"</span>), stateless: each request is answered in JSON, there is no session to keep.</dd>
            <dt>Authentication</dt>
            <dd>The header <span className="mono">Authorization: Bearer polo_…</span>, with an API key of yours; no OAuth. Without one Polo answers 401.</dd>
            <dt>Tools</dt>
            <dd><span className="mono">list_notes</span>, <span className="mono">get_note</span> (with read_notes) · <span className="mono">reply_to_note</span> (reply_notes)
                · <span className="mono">resolve_note</span> (resolve_notes; reply_notes too for its reply)</dd>
        </dl>

        <h3 className="ph-eyebrow">Claude Code</h3>
        <div className="ad-keyform-row">
            <label className="ad-field"><span className="ph-eyebrow">Key</span>
                <select className="ad-select" value={key?.id ?? ''} disabled={!key} onChange={e => { onChoose(e.target.value); setVisible(false); }}>
                    {!key && <option value="">No key to show</option>}
                    {usable.map(k => <option key={k.id} value={k.id}>{k.name} ({k.prefix}…)</option>)}
                </select></label>
            <label className="ad-field"><span className="ph-eyebrow">For</span>
                <select className="ad-select" value={scope} onChange={e => setScope(e.target.value as 'local' | 'user')}>
                    <option value="local">This project (local)</option>
                    <option value="user">All your projects (user)</option>
                </select></label>
            <button className="ad-btn" disabled={!key} onClick={show}>
                {visible ? <IconEyeOff className="icon" /> : <IconEye className="icon" />}{visible ? 'Hide the key' : 'Show the key'}</button>
        </div>
        {!key && <span className="ad-text">Make a key above (it gets the notes’ capabilities by default) to have it in the command.</span>}
        {missing.length > 0 && <span className="ad-message --error"><IconAlertTriangle className="icon" />
            This key lacks {missing.join(', ')}: the tools that need {missing.length === 1 ? 'it' : 'them'} refuse.</span>}
        {key && key.applications.length > 0 && <span className="ad-text">It reaches the notes of {key.applications.join(', ')} only.</span>}
        <div className="ad-secret"><code>{command(bearer)}</code>
            <button className="ad-btn" disabled={!key} onClick={() => copyWith('command', command)}>
                <IconClipboard className="icon" />{copied === 'command' ? 'Copied' : 'Copy'}</button></div>
        <span className="ad-text">Run it {scope === 'local' ? 'in the project’s folder' : 'anywhere'}; then <span className="mono">/mcp</span> in
            Claude Code lists polo and its tools.</span>

        <h3 className="ph-eyebrow">Other clients</h3>
        <span className="ad-text">The same server as JSON, as Claude Code’s <span className="mono">.mcp.json</span> writes it; other clients take
            the same url and headers. In a file the repository keeps, write <span className="mono">{'${POLO_API_KEY}'}</span> in place of the
            key: Claude Code reads it from your environment.</span>
        <div className="ad-secret --block"><pre>{json(bearer)}</pre>
            <button className="ad-btn" disabled={!key} onClick={() => copyWith('json', json)}>
                <IconClipboard className="icon" />{copied === 'json' ? 'Copied' : 'Copy'}</button></div>
        {failed && <span role="alert" className="ad-message --error"><IconAlertTriangle className="icon" />The browser did not let Polo copy it: Show the key, and copy it from the page.</span>}
        {error && <span role="alert" className="ad-message --error"><IconAlertTriangle className="icon" />{error}</span>}
    </section>;
};
