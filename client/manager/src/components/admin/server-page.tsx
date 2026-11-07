import React, { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIRequestResult, unwrap } from '@polo/common/api/common';
import { IGlobalConfiguration, patchGlobalConfigurationAPI, retrieveGlobalConfigurationAPI, TConfigurationValue } from '@polo/common/api/configuration';
import { useMe } from '@polo/common/state/me';
import {
    IconAlertCircle, IconAlertTriangle, IconCheck, IconCopy, IconDeviceFloppy, IconFileText, IconFilter, IconInfoCircle, IconServerCog,
} from '../home/icons';
import { showToast, Toast } from '../home/toast';
import { changes, get, patch, set } from './applications/draft';
import { IFormState, ISectionDefinition, Section } from './applications/fields';
import { Frame } from './frame';
import '../home/home.css';
import './admin.css';
import './applications/applications.css';

const restart = 'Needs a restart of Polo';
/** live are the global options Polo takes at once, without a restart */
const live = ['/max_concurrent_sessions', '/auth/roles'];

/** sections are the global options, as docs/configuration.md groups them; some are dimmed by the others */
const sections = (draft: TConfigurationValue): ISectionDefinition[] => {
    const https = Number(get(draft, 'port') ?? 8888) === 443;
    const integrations = get(draft, 'integrations.enabled') === true;
    return [
        { title: 'Server', note: restart, fields: [
            { path: 'host', label: 'Address', kind: 'text', help: 'The address Polo listens on.' },
            { path: 'port', label: 'Port', kind: 'num', help: 'With 443, Polo serves HTTPS, with the certificate and key below.' },
            { path: 'tls_cert', label: 'Certificate', kind: 'text', def: '', help: 'The file of the HTTPS certificate, read with port 443 only.', dim: !https },
            { path: 'tls_key', label: 'Certificate key', kind: 'text', def: '', help: 'The file of its private key.', dim: !https },
            { path: 'debug', label: 'Debug', kind: 'bool', def: false, help: 'Logs the output of the commands and serves pprof on 127.0.0.1:7779.' },
            { path: 'force_colors', label: 'Force colours', kind: 'bool', def: false, help: 'Tools colour their output even without a terminal; the build page draws it.' },
        ] },
        { title: 'Sessions', note: 'The folder needs a restart of Polo', fields: [
            { path: 'max_concurrent_sessions', label: 'Alive sessions', kind: 'num', help: 'Of every application together. Polo takes it at once.' },
            { path: 'sessions_folder', label: 'Sessions folder', kind: 'text', help: 'Where the clones and the folders of the sessions go. A relative path starts at Polo’s folder. Taken at the next start.' },
        ] },
        { title: 'Proxying', note: restart, fields: [
            { path: 'trusted_proxies', label: 'Trusted proxies', kind: 'list', def: ['private_ranges'],
                help: 'Whose X-Forwarded-* headers reach the sessions as they are: addresses, CIDRs, or private_ranges. Separated by commas.' },
            { path: 'subdomains.domain', label: 'Session subdomains', kind: 'text', def: '',
                help: '<alias>.<domain> opens a session, <branch>.<domain> the session of a branch. Needs a wildcard DNS record and certificate.' },
        ] },
        { title: 'Sign-in', note: restart, fields: [
            { path: 'auth.session_ttl', label: 'A sign-in lasts', kind: 'num', def: 12, unit: 'h' },
            { path: 'auth.cookie_domain', label: 'Cookie domain', kind: 'text', def: '',
                help: 'Shares the sign-in between hosts: example.com covers polo.example.com and the session subdomains.' },
        ] },
        { title: 'Coding agents', note: restart, fields: [
            { path: 'mcp.enabled', label: 'MCP server', kind: 'bool', def: false,
                help: 'At /_polo_/mcp: coding agents read the review notes, reply to them and resolve them, with an API key.' },
        ] },
        { title: 'Integrations', note: 'A second server, next to the main one', fields: [
            { path: 'integrations.enabled', label: 'Integrations server', kind: 'bool', def: false },
            { path: 'integrations.server.host', label: 'Address', kind: 'text', dim: !integrations },
            { path: 'integrations.server.port', label: 'Port', kind: 'num', dim: !integrations },
            { path: 'integrations.server.public_url', label: 'Public URL', kind: 'text', help: 'What the manager links to.', dim: !integrations },
            { path: 'integrations.tilt.enabled', label: 'Tilt dashboards', kind: 'bool', def: false,
                help: 'The build page links to the Tilt dashboard a session starts.', dim: !integrations },
        ] },
        { title: 'Preview', note: 'Features still taking shape', fields: [
            { path: 'features_preview.advanced_terminal_output', label: 'Terminal output', kind: 'bool', def: false,
                help: 'Runs the commands in a pseudo-terminal, and the build page shows it.' },
        ] },
    ];
};

type TNotice = { kind: 'error' | 'warning' | 'info'; text: string };

/** noticesOf are what the page says of the global section: where Polo reads it, what it does not run yet */
const noticesOf = (detail: IGlobalConfiguration): TNotice[] => {
    const notices: TNotice[] = [];
    if (!detail.path) return [{ kind: 'error', text: 'Polo reads no configuration file: add one next to it.' }];
    const others = detail.files.slice(0, -1).map(f => f.split('/').pop());
    if (others.length) {
        notices.push({ kind: 'warning', text: `${others.join(', ')} ${others.length === 1 ? 'has' : 'have'} a global section too: Polo reads only the last one, ${detail.file}’s.` });
    }
    for (const warning of detail.warnings) notices.push({ kind: 'warning', text: warning });
    if (!detail.files.length) notices.push({ kind: 'info', text: `No file has a global section: Polo runs with the defaults. Saving writes one in ${detail.file}.` });
    if (detail.restart) notices.push({ kind: 'info', text: `${detail.file} says what Polo doesn’t run with yet: Polo takes it at its next start.` });
    return notices;
};

/**
 * ServerPage is /_polo_/admin/server (design: Polo Admin Applications, its Server view): the global
 * section of the configuration, edited as a draft until it is saved in its file; Polo reads it at its
 * start (the roles apart, which the Access page writes, and max_concurrent_sessions, taken at once)
 */
export const ServerPage = () => {
    const { data: me } = useMe();
    const client = useQueryClient();
    const { data: detail, error } = useQuery({ queryKey: ['configuration', 'global'], queryFn: () => unwrap(retrieveGlobalConfigurationAPI()), retry: false });
    const [draft, setDraft] = useState<TConfigurationValue>(undefined);
    const [onlySet, setOnlySet] = useState(false);
    const [busy, setBusy] = useState(false);
    useEffect(() => { document.title = 'Server · Polo'; }, []);

    const saved: TConfigurationValue = detail?.set;
    const current = draft ?? saved;
    const state: IFormState = {
        draft: current, saved, defaults: detail?.defaults ?? {},
        change: (path, value) => setDraft((d: TConfigurationValue) => set(d ?? saved, path, value)),
    };
    const dirtyCount = current !== undefined && saved !== undefined ? changes(saved, current) : 0;
    const atOnce = dirtyCount > 0 && patch(saved, current).every(op => live.some(path => op.path === path || op.path.startsWith(`${path}/`)));
    const save = async () => {
        setBusy(true);
        const result = await patchGlobalConfigurationAPI(patch(saved, current), detail!.version);
        setBusy(false);
        if (result.result !== APIRequestResult.SUCCEEDED) {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: result.reason ? `Not saved: ${result.reason}` : 'Not saved: Polo’s log says why.' });
            return;
        }
        const global: IGlobalConfiguration = result.payload;
        setDraft(undefined);
        client.setQueryData(['configuration', 'global'], global);
        client.invalidateQueries({ queryKey: ['configuration'], exact: true });
        showToast({ icon: IconCheck, color: '#8fc79c', text: `Saved ${global.file}.${global.restart ? ' Restart Polo to take it.' : ''}` });
    };
    const notices = detail ? noticesOf(detail) : [];

    return <Frame title="Server" section="Administration" place="server" me={me} flush
        aside={<span className="ap-reading"><span className="ap-reading-dot" />Polo reads these at its start, the alive sessions at once</span>}>
        <div className="ap-page">
            <main className="ap-main">
                {error && <span className="ap-section-empty">The configuration could not be read: only admins see it.</span>}
                {detail && current !== undefined && <div className="ap-inner">
                    <div className="ap-head">
                        <div className="ap-eyebrow-row">
                            <span className="ph-eyebrow">Global</span>
                            {detail.file && <span className="ap-file-chip"><IconFileText className="icon" />{detail.file}</span>}
                        </div>
                        <h1 className="ap-title">Polo server</h1>
                        <span className="ap-remote"><IconServerCog className="icon" />Polo itself{detail.files.length ? `, from ${detail.file}` : ''}</span>
                    </div>
                    {notices.length > 0 && <div className="ap-issues">
                        {notices.map((notice, i) => <div key={i} className={`ap-issue --${notice.kind}`}>
                            {notice.kind === 'info' ? <IconInfoCircle className="icon" /> : notice.kind === 'error' ? <IconAlertCircle className="icon" /> : <IconAlertTriangle className="icon" />}
                            <span>{notice.text}</span>
                        </div>)}
                    </div>}
                    <div className="sv-tools">
                        <button type="button" className={`ap-only ${onlySet ? '--on' : ''}`} onClick={() => setOnlySet(!onlySet)} aria-pressed={onlySet}>
                            <IconFilter className="icon" />Only what’s set</button>
                    </div>
                    {sections(current).map(section => <Section key={section.title} section={section} state={state} onlySet={onlySet} />)}
                    {detail.yaml && <Yaml detail={detail} />}
                </div>}
            </main>
        </div>
        {dirtyCount > 0 && <div className="ap-savebar">
            <span className="ap-changed" />
            <span className="ap-savebar-text">
                <span>{`${dirtyCount} unsaved change${dirtyCount === 1 ? '' : 's'}`}</span>
                <span className="mono">{detail?.file} · {atOnce ? 'Polo takes it at once' : 'needs a restart of Polo'}</span>
            </span>
            <button type="button" className="ap-discard" onClick={() => setDraft(undefined)} disabled={busy}>Discard</button>
            <button type="button" className="ap-save" onClick={save} disabled={busy}>{busy ? 'Saving…' : 'Save'}<IconDeviceFloppy className="icon" /></button>
        </div>}
        <Toast />
    </Frame>;
};

/** Yaml is the global section as its file writes it (secrets masked): auth, webhooks and the rest the form leaves out */
const Yaml = ({ detail }: { detail: IGlobalConfiguration }) => {
    const lines = detail.yaml.replace(/\n$/, '').split('\n');
    return <section className="ap-section">
        <div className="ap-section-head"><h2>As written</h2><span>The whole section: sign-in, webhooks and the rest of it</span></div>
        <div className="ap-yaml">
            <div className="ap-yaml-head">
                <span className="mono">{detail.file} · global</span>
                <span className="ap-yaml-saved">As saved, secrets hidden</span>
                <button type="button" className="ad-btn" onClick={() => navigator.clipboard?.writeText(detail.yaml)}><IconCopy className="icon" />Copy</button>
            </div>
            <pre className="ap-yaml-code">{lines.map((line, i) => <span key={i} className="ap-yaml-line"><span className="ap-yaml-number">{i + 1}</span>{line}{'\n'}</span>)}</pre>
        </div>
    </section>;
};

export default ServerPage;
