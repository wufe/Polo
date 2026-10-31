import React, { useEffect, useMemo, useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIRequestResult, unwrap } from '@polo/common/api/common';
import {
    addApplicationConfigurationAPI, IApplicationConfiguration, IConfiguration, IConfiguredApplication, patchApplicationConfigurationAPI,
    retrieveApplicationConfigurationAPI, retrieveConfigurationAPI, TConfigurationValue,
} from '@polo/common/api/configuration';
import { useMe } from '@polo/common/state/me';
import { useStatus } from '@polo/common/state/queries';
import {
    IconAdjustmentsHorizontal, IconAlertCircle, IconAlertTriangle, IconArrowRight, IconBrandGit, IconCheck, IconCopy, IconDeviceFloppy, IconFileText, IconFilter,
    IconFolder, IconInfoCircle, IconPlus, IconTrash,
} from '../../home/icons';
import { showToast, Toast } from '../../home/toast';
import { Frame } from '../frame';
import { BranchesTab } from './branches-tab';
import { CommandsTab } from './commands-tab';
import { changes, get, patch, set } from './draft';
import { IFormState, ISectionDefinition, LinesInput, Section } from './fields';
import '../../home/home.css';
import '../admin.css';
import './applications.css';

// The tabs follow what an application needs first: what it is and where it answers, how its sessions run, which branches
type TTab = 'general' | 'run' | 'branches' | 'requests' | 'health' | 'checkout' | 'yaml';
const tabs: { key: TTab; label: string }[] = [
    { key: 'general', label: 'General' }, { key: 'run', label: 'Run' }, { key: 'branches', label: 'Branches' }, { key: 'requests', label: 'Requests' },
    { key: 'health', label: 'Health & lifecycle' }, { key: 'checkout', label: 'Checkout' }, { key: 'yaml', label: 'YAML' },
];
/** The tabs' former names, in the links made before */
const renamed: Record<string, TTab> = { commands: 'run', routing: 'requests', repository: 'checkout' };
/** The tabs of fields, where Only what’s set applies */
const forms: TTab[] = ['general', 'run', 'requests', 'health', 'checkout'];

const general: ISectionDefinition[] = [
    { title: 'Identity', note: 'Renaming makes it a new application', fields: [
        { path: 'name', label: 'Name', kind: 'text', required: true, help: 'Polo tells applications apart by name.' },
        { path: 'remote', label: 'Remote', kind: 'text', required: true, help: 'A git URL, or a folder of this machine. No password in it: the credentials below hold it.' },
    ] },
    { title: 'Signing in to the remote', note: 'An http(s) remote, for Polo’s own git commands: the sessions never get them', fields: [
        { path: 'credentials.username', label: 'Username', kind: 'text', def: 'git', help: 'Some servers (ibis) ignore it.' },
        { path: 'credentials.password', label: 'Password or key', kind: 'secret', help: 'Usually ${ENV_VAR}, read from Polo’s environment when used.' },
    ] },
    { title: 'Where it answers', note: 'Proxying applies at the next request', fields: [
        { path: 'is_default', label: 'Default application', kind: 'bool', def: false, help: 'Its main branch gets the requests no session claims.' },
        { path: 'default_hosts', label: 'Default on hosts', kind: 'list', def: [], example: 'app.example.com', help: 'There its main branch gets them, whichever application is the default. Host names, separated by commas.' },
        { path: 'target', label: 'Target', kind: 'text', def: 'http://127.0.0.1:{{port}}', help: 'Where Polo proxies the requests of a session.' },
    ] },
];
const health: ISectionDefinition[] = [
    { title: 'Health check', note: 'Polo probes the session until it answers, then keeps probing while it runs', fields: [
        { path: 'healthcheck.enabled', label: 'Health check', kind: 'bool', def: true },
        { path: 'healthcheck.url', label: 'Path', kind: 'text', def: '/', help: 'Joined to the target.' },
        { path: 'healthcheck.method', label: 'Method', kind: 'text', def: 'GET' },
        { path: 'healthcheck.status', label: 'Healthy status', kind: 'num', def: 200 },
        { path: 'healthcheck.retry_interval', label: 'Interval', kind: 'num', def: 30, unit: 's', help: 'Before the first probe, and between probes.' },
        { path: 'healthcheck.timeout', label: 'Probe timeout', kind: 'num', def: 20, unit: 's' },
        { path: 'healthcheck.max_retries', label: 'Misses before giving up', kind: 'num', def: 5, help: 'In a row.' },
    ] },
    { title: 'Warmup', note: 'Requests sent once the start commands are done, before the health check', fields: [
        { path: 'warmup.max_retries', label: 'Attempts', kind: 'num', def: 0, help: 'For each URL (0 and 1: one). One that keeps failing is logged; the session goes on.' },
        { path: 'warmup.retry_interval', label: 'Between attempts', kind: 'num', def: 5, unit: 's', help: '-1 for no wait.' },
    ] },
    { title: 'Startup', note: 'When a build or a health check fails', fields: [
        { path: 'startup.retries', label: 'Retries', kind: 'num', def: 0, help: 'How many times a failed session is started again.' },
        { path: 'startup.timeout', label: 'Timeout', kind: 'num', def: 300, unit: 's', help: 'For the start commands and the warmup together.' },
    ] },
    { title: 'Sessions', note: 'How many, and when they stop by themselves', fields: [
        { path: 'max_concurrent_sessions', label: 'Alive sessions', kind: 'num', def: 5, help: 'Of this application.' },
        { path: 'recycle.inactivity_timeout', label: 'Stop when unused for', kind: 'num', def: 3600, unit: 's', help: 'Watched branches never stop. A negative value turns it off.' },
    ] },
];
const requests: ISectionDefinition[] = [
    { title: 'Requests', note: 'What the session gets', fields: [
        { path: 'host', label: 'Host', kind: 'text', def: '', help: 'The Host the session gets (default: the target’s).' },
        { path: 'preserve_host', label: 'Keep the client’s Host', kind: 'bool', def: false, help: 'Instead of the host of the target.' },
    ] },
    { title: 'Headers', note: 'Changes to the requests sent to the session, in this order', fields: [
        { path: 'headers.replace', label: 'Replace', kind: 'lines', def: [], example: 'X-Forwarded-Proto=https', help: 'Name=value, one a line: sets the header only when the request has it.' },
        { path: 'headers.add', label: 'Add', kind: 'lines', def: [], example: 'X-Preview=1', help: 'Adds a value to the header.' },
        { path: 'headers.set', label: 'Set', kind: 'lines', def: [], help: 'Sets the header, replacing its values.' },
        { path: 'headers.del', label: 'Remove', kind: 'lines', def: [], example: 'Authorization', help: 'Header names, one a line.' },
    ] },
];
/** After the forwards: the helper is what Polo adds to the pages the session answers */
const helper: ISectionDefinition = { title: 'Helper', note: 'Injected into the HTML pages of the sessions', fields: [
    { path: 'helper.position', label: 'Position', kind: 'choice', def: 'bottom-left',
        options: [['bottom-left', 'Bottom left'], ['bottom-right', 'Bottom right'], ['top-left', 'Top left'], ['top-right', 'Top right']] },
    { path: 'helper.injection.always', label: 'Into fragments too', kind: 'bool', def: false, help: 'HTML responses without a <body>, wrapped in one. Pages with a <body> always get it.' },
    { path: 'helper.injection.only', label: 'Fragments of these paths', kind: 'lines', def: [], example: '^/partials/', help: 'The same, only where the path matches one of these regexes, one a line.' },
] };
/** With runtime: kubernetes, above the commands: the release that is the session */
const kubernetes: ISectionDefinition[] = [
    { title: 'Helm', note: 'Each session is a release, in a namespace of its own', fields: [
        { path: 'kubernetes.helm.chart', label: 'Chart', kind: 'text', required: true, example: './deploy/chart', help: 'A folder of the checkout, or a chart reference (oci://…, repo/chart).' },
        { path: 'kubernetes.helm.version', label: 'Chart version', kind: 'text', help: '--version, for a chart reference.' },
        { path: 'kubernetes.helm.release', label: 'Release', kind: 'text', defText: 'the id of the application', help: 'Accepts placeholders.' },
        { path: 'kubernetes.helm.values', label: 'Value files', kind: 'lines', def: [], example: 'deploy/values-preview.yaml', help: 'Of the checkout, one a line (--values).' },
        { path: 'kubernetes.helm.values_inline', label: 'Values', kind: 'block', example: 'image:\n  tag: "{{commit}}"', help: 'A values document, after the files; placeholders ({{port2}} picks a port, as in commands).' },
        { path: 'kubernetes.helm.set', label: 'Set', kind: 'pairs', example: 'image.tag={{commit}}', help: '--set key=value, one a line; the values accept placeholders.' },
    ] },
    { title: 'Exposed', note: 'Where Polo proxies the requests of a session', fields: [
        { path: 'kubernetes.expose.service', label: 'Service', kind: 'text', required: true, example: 'web' },
        { path: 'kubernetes.expose.port', label: 'Port', kind: 'num', required: true, help: 'Of the service.' },
        { path: 'kubernetes.expose.mode', label: 'Reached', kind: 'choice', help: 'cluster: by its DNS name, from a Polo running in the cluster; port-forward: through kubectl, from anywhere.',
            options: [['', 'cluster in a pod, else port-forward'], ['cluster', 'cluster'], ['port-forward', 'port-forward']] },
        { path: 'kubernetes.ready.deployments', label: 'Wait for', kind: 'lines', defText: 'every deployment of the namespace', help: 'The deployments that must be available, one a line.' },
    ] },
    { title: 'Cluster', fields: [
        { path: 'kubernetes.context', label: 'Context', kind: 'text', defText: 'in the cluster in a pod, else the current one', help: 'The kubectl context.' },
        { path: 'kubernetes.kubeconfig', label: 'Kubeconfig', kind: 'text', help: 'The kubeconfig file.' },
        { path: 'kubernetes.namespace', label: 'Namespace', kind: 'text', def: 'polo-{{dns_name}}', help: 'Of a session. Accepts placeholders; made a DNS label.' },
        { path: 'kubernetes.labels', label: 'Labels', kind: 'pairs', example: 'team=web', help: 'Of the namespace, next to Polo’s own: key=value, one a line.' },
    ] },
];
const runtimes: [string, string][] = [
    ['shell', 'The commands run on this host: they build the application and start it.'],
    ['kubernetes', 'Each session is a Helm release in a namespace of its own; Polo installs it, waits for it, and proxies to a service.'],
];
/** Below the commands */
const ports: ISectionDefinition = { title: 'Ports', note: 'What {{port}}, {{port2}}… pick from', fields: [
    { path: 'port.except', label: 'Never pick', kind: 'ints', def: [], example: '5432, 6379', help: 'Ports in use on this machine that Polo should leave alone.' },
] };
const checkout: ISectionDefinition[] = [
    { title: 'Paths', note: 'For monorepos: only what the sessions need', fields: [
        { path: 'paths', label: 'Folders', kind: 'lines', defText: 'the whole repository', example: 'apps/web', help:
            'One a line, from the root of the repository. The sessions get them with the files at the root and in the folders above; a watched branch is built again only for the commits that change something there.' },
    ] },
    { title: 'Fetching', fields: [
        { path: 'fetch.interval', label: 'Fetch every', kind: 'num', def: 60, unit: 's', help: 'Webhooks fetch right away.' },
        { path: 'disable_terminal_prompt', label: 'No password prompt', kind: 'bool', def: true, help: 'A remote asking for a password fails instead of waiting.' },
        { path: 'recurse_submodules', label: 'Submodules', kind: 'bool', def: true, help: 'Clone the submodules too.' },
    ] },
    { title: 'Session folders', fields: [
        { path: 'use_folder_copy', label: 'Copy instead of cloning', kind: 'bool', def: false, help: 'Each session copies the application’s own clone.' },
        { path: 'clean_on_exit', label: 'Delete when done', kind: 'bool', def: true, help: 'The folder of a session goes away with it.' },
    ] },
];
const replaces: [string, string][] = [
    ['overlap', 'The new session starts next to the old one; the old one stops once the new one is ready.'],
    ['stop_first', 'Builds the new one, then stops the old one right before it serves. For apps that can’t run twice.'],
    ['confirm', 'Like stop_first, but once built it waits for a builder to switch.'],
];

const isFolder = (remote: string) => /^(\/|\.|~|[A-Za-z]:\\)/.test(remote);
/** short is a remote as the list shows it: owner/repository, or the end of a folder */
const short = (remote: string) => {
    if (isFolder(remote)) {
        const parts = remote.split('/').filter(Boolean);
        return parts.length > 2 ? `…/${parts.slice(-2).join('/')}` : remote;
    }
    const path = remote.replace(/^[a-z+]+:\/\/[^/]+\//i, '').replace(/^[^@]+@[^:]+:/, '').replace(/\.git$/, '');
    return path || remote;
};

type TIssue = { kind: 'error' | 'warning' | 'info'; text: string; tab?: TTab };

/** hostName is a host as Polo compares them: lower case, without its port or a final dot */
const hostName = (host: string) => host.trim().toLowerCase().replace(/:\d+$/, '').replace(/\.$/, '');

/** issuesOf are what the page says of an application: why Polo leaves it out, its warnings, a second default, a host another lists */
const issuesOf = (application: IConfiguredApplication | undefined, configuration: IConfiguration | undefined, isDefault: boolean, hosts: string[], name: string): TIssue[] => {
    const issues: TIssue[] = [];
    if (application?.error) issues.push({ kind: 'error', text: application.error });
    for (const warning of application?.warnings ?? []) issues.push({ kind: 'warning', text: warning });
    const applications = (configuration?.files ?? []).flatMap(f => f.applications).filter(a => a.name !== name);
    const others = applications.filter(a => a.isDefault).map(a => a.name);
    if (isDefault && others.length) {
        issues.push({ kind: 'warning', text: `Also the default: ${others.join(', ')}. Only one gets the requests no session claims.`, tab: 'general' });
    }
    for (const host of [...new Set(hosts.map(hostName))]) {
        const owners = applications.filter(a => (a.defaultHosts ?? []).includes(host)).map(a => a.name);
        if (owners.length) issues.push({ kind: 'warning', text: `${host} is a default host of ${owners.join(', ')} too. Only one of them gets its requests.`, tab: 'general' });
    }
    if (application && !application.error && !application.loaded) issues.push({ kind: 'info', text: 'Polo loads it within 2 seconds.' });
    if (application?.loaded && !application.applied && !application.error) {
        issues.push({ kind: 'info', text: 'Polo still runs what the file said before: it reads it again within 2 seconds.' });
    }
    return issues;
};

/**
 * ApplicationsPage is /_polo_/admin/applications/:name/:tab (design: Polo Admin Applications): the
 * configuration files and their applications, each edited in tabs; the changes are a draft until
 * they are saved in the file, which Polo reads again every 2 seconds
 */
export const ApplicationsPage = () => {
    const { data: me } = useMe();
    const { name: routeName, tab: routeTab } = useParams();
    const [search, setSearch] = useSearchParams();
    const navigate = useNavigate();
    const client = useQueryClient();
    const adding = search.get('add');
    const tab: TTab = tabs.some(t => t.key === routeTab) ? routeTab as TTab : renamed[routeTab ?? ''] ?? 'general';
    const { data: configuration, error } = useQuery({ queryKey: ['configuration'], queryFn: () => unwrap(retrieveConfigurationAPI()), retry: false });
    const first = configuration?.files.flatMap(f => f.applications).find(a => a.name)?.name;
    const name = adding ? undefined : routeName;
    // A new application takes the defaults of any other
    const { data: detail } = useQuery({
        queryKey: ['configuration', name ?? first],
        queryFn: () => unwrap(retrieveApplicationConfigurationAPI((name ?? first)!)),
        enabled: !!(name ?? first),
        retry: false,
    });
    const { data: status } = useStatus();
    const [drafts, setDrafts] = useState<Record<string, TConfigurationValue>>({});
    const [onlySet, setOnlySet] = useState(false);
    const [busy, setBusy] = useState(false);
    useEffect(() => { document.title = 'Applications · Polo'; }, []);
    useEffect(() => {
        if (!routeName && !adding && first) navigate(`/_polo_/admin/applications/${encodeURIComponent(first)}`, { replace: true });
    }, [routeName, adding, first]);

    const draftKey = adding ? `new:${adding}` : name ?? '';
    const saved: TConfigurationValue = adding ? {} : name && detail?.name === name ? detail.set : undefined;
    const draft: TConfigurationValue = drafts[draftKey] ?? (adding ? { name: '', remote: '', commands: { start: [], stop: [] } } : saved);
    const listed = configuration?.files.flatMap(f => f.applications.map(a => ({ ...a, file: f }))).find(a => a.name === name);
    const state: IFormState = {
        draft, saved, defaults: detail?.defaults ?? {},
        change: (path, value) => setDrafts(d => ({ ...d, [draftKey]: set(d[draftKey] ?? draft, path, value) })),
    };
    const dirtyCount = draft !== undefined && saved !== undefined ? changes(saved, draft) : 0;
    const isDefault = Boolean(get(draft, 'is_default'));
    const onKubernetes = get(draft, 'runtime') === 'kubernetes';
    const hosts = get(draft, 'default_hosts');
    const issues = issuesOf(listed, configuration, isDefault, Array.isArray(hosts) ? hosts.map(String) : [], name ?? '');
    const live = status?.applicationsByName?.[name ?? ''];
    const defaults = (configuration?.files ?? []).flatMap(f => f.applications).filter(a => a.isDefault).length;
    const unsaved = (key: string) => drafts[key] !== undefined;

    const go = (to: string) => navigate(to);
    const discard = () => setDrafts(d => {
        const next = { ...d };
        delete next[draftKey];
        return next;
    });
    const save = async () => {
        setBusy(true);
        const result = adding
            ? await addApplicationConfigurationAPI(adding, draft)
            : await patchApplicationConfigurationAPI(name!, patch(saved, draft), detail!.version);
        setBusy(false);
        if (result.result !== APIRequestResult.SUCCEEDED) {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: result.reason ? `Not saved: ${result.reason}` : 'Not saved: Polo’s log says why.' });
            return;
        }
        const application: IApplicationConfiguration = result.payload;
        discard();
        client.setQueryData(['configuration', application.name], application);
        client.invalidateQueries({ queryKey: ['configuration'], exact: true });
        showToast({ icon: IconCheck, color: '#8fc79c', text: `Saved ${application.file}. ${application.applied ? 'Polo runs it.' : 'Polo takes it within 2 seconds.'}` });
        if (adding || application.name !== name) {
            setSearch({});
            navigate(`/_polo_/admin/applications/${encodeURIComponent(application.name)}/${tab}`, { replace: true });
        }
    };

    const counts: Partial<Record<TTab, number>> = {
        run     : ['start', 'stop', 'clean'].reduce((n, g) => n + (draft?.commands?.[g]?.length ?? 0), 0),
        branches: Array.isArray(draft?.branches) ? draft.branches.length : 0,
        requests: Array.isArray(draft?.forwards) ? draft.forwards.length : 0,
    };
    const refs = useMemo(() => ({
        branches: Object.keys(live?.branchesMap ?? {}).sort(),
        tags    : Object.keys(live?.tagsMap ?? {}).sort(),
    }), [live]);

    return <Frame title="Applications" section="Administration" place="applications" me={me} flush
        aside={<span className="ap-reading"><span className="ap-reading-dot" />Polo reads the files again every {configuration?.interval ?? 2} seconds</span>}>
        <div className="ap-page">
            <aside className="ap-list">
                {error && <span className="ap-section-empty">The configuration could not be read: only admins see it.</span>}
                {configuration?.files.map(file => <div key={file.path} className="ap-file">
                    <span className="ap-file-name" title={file.path}><IconFileText className="icon" />{file.name}</span>
                    {file.error && file.applications.length === 0 && <span className="ap-file-error">{file.error}</span>}
                    {file.applications.map(application => {
                        const count = (application.error ? 1 : 0) + application.warnings.length + (application.isDefault && defaults > 1 ? 1 : 0);
                        const Icon = isFolder(application.remote) ? IconFolder : IconBrandGit;
                        const current = !adding && application.name === name;
                        return <button key={application.index} type="button" className={`ap-item ${current ? '--active' : ''}`}
                            disabled={!application.name} onClick={() => go(`/_polo_/admin/applications/${encodeURIComponent(application.name)}/${tab}`)}>
                            <Icon className="icon" />
                            <span className="ap-item-text">
                                <span className="ap-item-name">{application.name || `#${application.index + 1} (no name)`}</span>
                                <span className="ap-item-sub">{short(application.remote)}</span>
                            </span>
                            <span className="ap-item-marks">
                                {unsaved(application.name) && <span className="ap-changed" title="Unsaved changes" />}
                                {count > 0 && <span className={`ap-count ${application.error ? '--error' : ''}`} title={[application.error, ...application.warnings].filter(Boolean).join('\n')}>{count}</span>}
                            </span>
                        </button>;
                    })}
                    <button type="button" className={`ap-item-add ${adding === file.name ? '--active' : ''}`}
                        onClick={() => go(`/_polo_/admin/applications/new/general?add=${encodeURIComponent(file.name)}`)}>
                        <IconPlus className="icon" />Add to <span className="mono">{file.name}</span></button>
                </div>)}
                {(configuration?.removed.length ?? 0) > 0 && <div className="ap-file">
                    <span className="ap-file-name">No longer in a file</span>
                    <span className="ap-file-error">{configuration!.removed.join(', ')}: Polo runs them until it restarts.</span>
                </div>}
            </aside>
            <main className="ap-main">
                {draft !== undefined && <div className="ap-inner">
                    <div className="ap-head">
                        <div className="ap-eyebrow-row">
                            <span className="ph-eyebrow">Application</span>
                            <span className="ap-file-chip"><IconFileText className="icon" />{adding ?? detail?.file}</span>
                            {adding && <span className="ap-new">New</span>}
                        </div>
                        <h1 className="ap-title">{get(draft, 'name') || (adding ? 'New application' : name)}</h1>
                        {get(draft, 'remote') && <span className="ap-remote">{isFolder(get(draft, 'remote')) ? <IconFolder className="icon" /> : <IconBrandGit className="icon" />}{get(draft, 'remote')}</span>}
                    </div>
                    {issues.length > 0 && <div className="ap-issues">
                        {issues.map((issue, i) => <div key={i} className={`ap-issue --${issue.kind}`}>
                            {issue.kind === 'info' ? <IconInfoCircle className="icon" /> : issue.kind === 'error' ? <IconAlertCircle className="icon" /> : <IconAlertTriangle className="icon" />}
                            <span>{issue.text}</span>
                            {issue.tab && issue.tab !== tab && <button type="button" className="ap-issue-go" onClick={() => go(`/_polo_/admin/applications/${encodeURIComponent(name ?? '')}/${issue.tab}`)}>
                                {tabs.find(t => t.key === issue.tab)!.label}<IconArrowRight className="icon" /></button>}
                        </div>)}
                    </div>}
                    <div className="ap-tabs">
                        <div className="ap-tab-list" role="tablist">
                            {tabs.filter(t => !adding || t.key !== 'yaml').map(t => <button key={t.key} type="button" role="tab" aria-selected={t.key === tab}
                                className={`ap-tab ${t.key === tab ? '--active' : ''}`}
                                onClick={() => adding ? go(`/_polo_/admin/applications/new/${t.key}?add=${encodeURIComponent(adding)}`) : go(`/_polo_/admin/applications/${encodeURIComponent(name ?? '')}/${t.key}`)}>
                                {t.label}
                                {counts[t.key] !== undefined && <small>{counts[t.key]}</small>}
                                {issues.some(i => i.tab === t.key) && <span className="ap-tab-dot" />}
                            </button>)}
                        </div>
                        {forms.includes(tab) &&
                            <button type="button" className={`ap-only ${onlySet ? '--on' : ''}`} onClick={() => setOnlySet(!onlySet)} aria-pressed={onlySet}>
                                <IconFilter className="icon" />Only what’s set</button>}
                    </div>
                    {tab === 'general' && <>
                        {general.map(section => <Section key={section.title} section={section} state={state} onlySet={onlySet} />)}
                        {!adding && name && <Access name={name} roles={get(draft, 'roles')} go={go} />}
                    </>}
                    {tab === 'run' && <>
                        <Section section={{ title: 'Runtime', note: 'Where the sessions run', fields: [] }} state={state} onlySet={false}>
                            <Runtime state={state} />
                        </Section>
                        {onKubernetes && kubernetes.map(section => <Section key={section.title} section={section} state={state} onlySet={onlySet} />)}
                        <Section section={{ title: 'Commands', note: onKubernetes ? 'Optional, on this host, around the release' : 'What the sessions run', fields: [] }}
                            state={state} onlySet={false}>
                            <CommandsTab state={state} kubernetes={onKubernetes} />
                        </Section>
                        <Section section={ports} state={state} onlySet={onlySet} />
                    </>}
                    {tab === 'branches' && <>
                        <BranchesTab state={state} branches={refs.branches} tags={refs.tags}
                            fetchInterval={get(draft, 'fetch.interval') ?? get(detail?.defaults, 'fetch.interval') ?? 60} />
                        <Section section={{ title: 'New commits', note: 'Of the branches a rule watches', fields: [] }} state={state} onlySet={false}>
                            <Replace state={state} />
                        </Section>
                    </>}
                    {tab === 'requests' && <>
                        {requests.map(section => <Section key={section.title} section={section} state={state} onlySet={onlySet} />)}
                        <Forwards state={state} />
                        <Section section={helper} state={state} onlySet={onlySet} />
                    </>}
                    {tab === 'health' && health.map(section => <Section key={section.title} section={{
                        ...section,
                        fields: section.fields.map(f => ({ ...f, dim: section.title === 'Health check' && f.path !== 'healthcheck.enabled' && get(draft, 'healthcheck.enabled') === false })),
                    }} state={state} onlySet={onlySet}>
                        {section.title === 'Warmup' && <WarmupURLs state={state} />}
                    </Section>)}
                    {tab === 'checkout' && checkout.map(section => <Section key={section.title} section={section} state={state} onlySet={onlySet} />)}
                    {tab === 'yaml' && detail && <Yaml detail={detail} />}
                </div>}
                {!draft && !error && configuration && !first && !adding && <div className="ph-empty">No application yet: add one to a file.</div>}
            </main>
        </div>
        {(dirtyCount > 0 || adding) && <div className="ap-savebar">
            <span className="ap-changed" />
            <span className="ap-savebar-text">
                <span>{adding ? 'A new application' : `${dirtyCount} unsaved change${dirtyCount === 1 ? '' : 's'}`}</span>
                <span className="mono">{adding ?? detail?.file}</span>
            </span>
            <button type="button" className="ap-discard" onClick={() => { discard(); if (adding) setSearch({}); }} disabled={busy}>Discard</button>
            <button type="button" className="ap-save" onClick={save} disabled={busy}>{busy ? 'Saving…' : 'Save'}<IconDeviceFloppy className="icon" /></button>
        </div>}
        <Toast />
    </Frame>;
};

/** Replace is how a new commit of a watched branch replaces its session (recycle.replace) */
const Replace = ({ state }: { state: IFormState }) => {
    const current = get(state.draft, 'recycle.replace') ?? 'overlap';
    const watched = Array.isArray(state.draft?.branches) && state.draft.branches.some((b: TConfigurationValue) => b?.watch);
    return <div className="ap-replace">
        <div className="ap-field-text">
            <span className="ap-field-label">Replacing a session</span>
            <span className="ap-field-key">recycle.replace</span>
            <span className="ap-field-help">When a watched branch gets a new commit.{watched ? '' : ' No rule watches a branch: nothing is replaced.'}</span>
        </div>
        <div className="ap-replace-options" role="radiogroup">
            {replaces.map(([key, text]) => <button key={key} type="button" role="radio" aria-checked={current === key}
                className={`ap-replace-option ${current === key ? '--on' : ''}`}
                onClick={() => state.change('recycle.replace', key === 'overlap' ? undefined : key)}>
                <span className="ap-radio" />
                <span className="ap-replace-text"><span className="mono">{key}{key === 'overlap' && <small> default</small>}</span><span>{text}</span></span>
            </button>)}
        </div>
    </div>;
};

/** Runtime is where the sessions run (runtime): the kubernetes options keep their values while it is shell */
const Runtime = ({ state }: { state: IFormState }) => {
    const current = get(state.draft, 'runtime') ?? 'shell';
    return <div className="ap-replace">
        <div className="ap-field-text">
            <span className="ap-field-label">Runtime</span>
            <span className="ap-field-key">runtime</span>
            <span className="ap-field-help">The commands below run with either.</span>
        </div>
        <div className="ap-replace-options" role="radiogroup">
            {runtimes.map(([key, text]) => <button key={key} type="button" role="radio" aria-checked={current === key}
                className={`ap-replace-option ${current === key ? '--on' : ''}`}
                onClick={() => state.change('runtime', key === 'shell' ? undefined : key)}>
                <span className="ap-radio" />
                <span className="ap-replace-text"><span className="mono">{key}{key === 'shell' && <small> default</small>}</span><span>{text}</span></span>
            </button>)}
        </div>
    </div>;
};

/** Access is who may use the application: its roles, which the Access page sets */
const Access = ({ name, roles, go }: { name: string; roles: TConfigurationValue; go: (to: string) => void }) => {
    const own = roles && typeof roles === 'object' && !Array.isArray(roles) ? Object.keys(roles) : [];
    return <section className="ap-section">
        <div className="ap-section-head"><h2>Who may use it</h2><span>Set on the Access page</span></div>
        <div className="ap-field">
            <div className="ap-field-text">
                <span className="ap-field-label">Roles</span>
                <span className="ap-field-key">roles</span>
                <span className="ap-field-help">{own.length
                    ? `It says itself what ${own.join(', ')} may; the other roles have what every application gives them.`
                    : 'Each role has what every application gives it.'}</span>
            </div>
            <div className="ap-field-control">
                <button type="button" className="ad-btn ap-access" onClick={() => go(`/_polo_/admin/access/${encodeURIComponent(name)}`)}>
                    Open its access<IconArrowRight className="icon" /></button>
            </div>
        </div>
    </section>;
};

/** WarmupURLs are the requests of the warmup, one after the other */
const WarmupURLs = ({ state }: { state: IFormState }) => {
    const urls: Record<string, TConfigurationValue>[] = Array.isArray(get(state.draft, 'warmup.urls')) ? get(state.draft, 'warmup.urls') : [];
    const write = (next: Record<string, TConfigurationValue>[]) => state.change('warmup.urls', next.length ? next : undefined);
    const update = (i: number, key: string, value: TConfigurationValue) => write(urls.map((url, j) => {
        if (j !== i) return url;
        const next = { ...url, [key]: value };
        if (value === undefined || value === '') delete next[key];
        return next;
    }));
    const number = (text: string) => text === '' ? undefined : Number(text);
    return <div className="ap-warmups">
        {urls.map((url, i) => <div key={i} className="ap-forward">
            <label className="ad-field --grow"><span className="ap-field-key">URL</span>
                <input className="ad-input" value={url.url ?? ''} spellCheck={false} placeholder="http://127.0.0.1:{{port}}/" onChange={e => update(i, 'url', e.target.value)} /></label>
            <label className="ad-field ap-short"><span className="ap-field-key">Method</span>
                <input className="ad-input" value={url.method ?? ''} spellCheck={false} placeholder="GET" onChange={e => update(i, 'method', e.target.value)} /></label>
            <label className="ad-field ap-short"><span className="ap-field-key">Status</span>
                <input className="ad-input" type="number" value={url.status ?? ''} placeholder="200" onChange={e => update(i, 'status', number(e.target.value))} /></label>
            <label className="ad-field ap-short"><span className="ap-field-key">Timeout (s)</span>
                <input className="ad-input" type="number" value={url.timeout ?? ''} placeholder="20" onChange={e => update(i, 'timeout', number(e.target.value))} /></label>
            <button type="button" className="ad-square" title="Delete the URL" onClick={() => write(urls.filter((_, j) => j !== i))}><IconTrash className="icon" /></button>
        </div>)}
        <div className="ap-forward-adds">
            <button type="button" className="ap-add" onClick={() => write([...urls, { url: '' }])}><IconPlus className="icon" />Warmup URL</button>
        </div>
    </div>;
};

const protocols = ['HTTP', 'HTTPS', 'TCP', 'UDP'];
/** The keys of a forward by the protocols it has: switching from one kind to the other drops the other's */
const httpKeys = ['pattern', 'to', 'host', 'headers'];
const portKeys = ['source_host', 'source_port', 'destination_host', 'destination_port'];
const headerLists: [string, string, string][] = [
    ['replace', 'Replace', 'Name=value, one a line: only when the request has it'], ['add', 'Add', 'Name=value: adds a value'],
    ['set', 'Set', 'Name=value: replaces its values'], ['del', 'Remove', 'Header names'],
];

/** Forwards are the requests that go somewhere else than the session's target, checked in order */
const Forwards = ({ state }: { state: IFormState }) => {
    const forwards: Record<string, TConfigurationValue>[] = Array.isArray(state.draft?.forwards) ? state.draft.forwards : [];
    const [open, setOpen] = useState<number | null>(null);
    const write = (next: Record<string, TConfigurationValue>[]) => state.change('forwards', next.length ? next : undefined);
    const update = (i: number, change: Record<string, TConfigurationValue>) => write(forwards.map((forward, j) => {
        if (j !== i) return forward;
        const next = { ...forward, ...change };
        for (const key of Object.keys(change)) if (change[key] === undefined || change[key] === '') delete next[key];
        return next;
    }));
    const switchTo = (i: number, protocol: string) => {
        const tcp = protocol === 'TCP' || protocol === 'UDP';
        const forward = Object.fromEntries(Object.entries(forwards[i]).filter(([key]) => !(tcp ? httpKeys : portKeys).includes(key)));
        write(forwards.map((f, j) => j === i ? { ...forward, protocol: protocol === 'HTTP' ? undefined : protocol } : f)
            .map(f => Object.fromEntries(Object.entries(f).filter(([, value]) => value !== undefined))));
    };
    return <section className="ap-section">
        <div className="ap-section-head"><h2>Forwards</h2><span>Checked in order, before the target</span></div>
        {forwards.map((forward, i) => {
            const protocol = String(forward.protocol ?? 'HTTP').toUpperCase();
            const tcp = protocol === 'TCP' || protocol === 'UDP';
            const headers = (forward.headers ?? {}) as Record<string, TConfigurationValue>;
            const changeHeader = (key: string, value: TConfigurationValue) => {
                const next = { ...headers, [key]: value };
                if (value === undefined) delete next[key];
                update(i, { headers: Object.keys(next).length ? next : undefined });
            };
            const options = !tcp && (forward.host || Object.keys(headers).length > 0);
            return <div key={i} className="ap-forward">
                <label className="ad-field"><span className="ap-field-key">Protocol</span>
                    <select className="ad-select ap-forward-protocol" value={protocols.includes(protocol) ? protocol : 'HTTP'} onChange={e => switchTo(i, e.target.value)}>
                        {protocols.map(p => <option key={p} value={p}>{p}</option>)}
                    </select></label>
                {tcp ? <>
                    <label className="ad-field --grow"><span className="ap-field-key">Polo listens on</span>
                        <span className="ap-forward-pair">
                            <input className="ad-input" value={forward.source_host ?? ''} placeholder="0.0.0.0" onChange={e => update(i, { source_host: e.target.value })} />
                            <input className="ad-input" value={forward.source_port ?? ''} placeholder="port" onChange={e => update(i, { source_port: e.target.value })} />
                        </span></label>
                    <IconArrowRight className="icon ap-forward-arrow" />
                    <label className="ad-field --grow"><span className="ap-field-key">Goes to</span>
                        <span className="ap-forward-pair">
                            <input className="ad-input" value={forward.destination_host ?? ''} placeholder="127.0.0.1" onChange={e => update(i, { destination_host: e.target.value })} />
                            <input className="ad-input" value={forward.destination_port ?? ''} placeholder="{{port2}}" onChange={e => update(i, { destination_port: e.target.value })} />
                        </span></label>
                </> : <>
                    <label className="ad-field --grow"><span className="ap-field-key">Path pattern</span>
                        <input className="ad-input" value={forward.pattern ?? ''} spellCheck={false} placeholder="^/api/(.*)" onChange={e => update(i, { pattern: e.target.value })} /></label>
                    <IconArrowRight className="icon ap-forward-arrow" />
                    <label className="ad-field --grow"><span className="ap-field-key">Goes to</span>
                        <input className="ad-input" value={forward.to ?? ''} spellCheck={false} placeholder="http://127.0.0.1:{{port2}}/$1" onChange={e => update(i, { to: e.target.value })} /></label>
                </>}
                <span className="ap-forward-tools">
                    {!tcp && <button type="button" className="ap-options" onClick={() => setOpen(open === i ? null : i)} aria-expanded={open === i}>
                        <IconAdjustmentsHorizontal className="icon" />Options{options ? ' · set' : ''}</button>}
                    <button type="button" className="ad-square" title="Delete the forward" onClick={() => write(forwards.filter((_, j) => j !== i))}><IconTrash className="icon" /></button>
                </span>
                {!tcp && open === i && <div className="ap-command-options ap-forward-options">
                    <label className="ad-field"><span className="ap-field-key">host: the Host header it gets (default: the host of where it goes)</span>
                        <input className="ad-input" value={forward.host ?? ''} spellCheck={false} onChange={e => update(i, { host: e.target.value })} /></label>
                    <div className="ap-forward-headers">
                        {headerLists.map(([key, label, help]) => <label key={key} className="ad-field"><span className="ap-field-key">headers.{key}: {help}</span>
                            <LinesInput value={headers[key]} label={`${label} headers of forward ${i + 1}`} onChange={value => changeHeader(key, value)} /></label>)}
                    </div>
                </div>}
            </div>;
        })}
        <div className="ap-forward-adds">
            <button type="button" className="ap-add" onClick={() => write([...forwards, { pattern: '', to: '' }])}><IconPlus className="icon" />Path forward</button>
            <button type="button" className="ap-add" onClick={() => write([...forwards, { protocol: 'TCP', source_port: '', destination_host: '127.0.0.1', destination_port: '' }])}>
                <IconPlus className="icon" />TCP port</button>
        </div>
    </section>;
};

/** Yaml is the application as its file writes it */
const Yaml = ({ detail }: { detail: IApplicationConfiguration }) => {
    const lines = detail.yaml.replace(/\n$/, '').split('\n');
    return <div className="ap-yaml">
        <div className="ap-yaml-head">
            <span className="mono">{detail.file} · applications › {detail.name}</span>
            <span className="ap-yaml-saved">As saved</span>
            <button type="button" className="ad-btn" onClick={() => navigator.clipboard?.writeText(detail.yaml)}><IconCopy className="icon" />Copy</button>
        </div>
        <pre className="ap-yaml-code">{lines.map((line, i) => <span key={i} className="ap-yaml-line"><span className="ap-yaml-number">{i + 1}</span>{line}{'\n'}</span>)}</pre>
    </div>;
};

export default ApplicationsPage;
