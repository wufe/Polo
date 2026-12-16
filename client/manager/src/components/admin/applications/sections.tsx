import React, { useState } from 'react';
import { TConfigurationValue } from '@polo/common/api/configuration';
import { IconAdjustmentsHorizontal, IconArrowRight, IconPlus, IconTrash } from '../../home/icons';
import { get } from './draft';
import { IFormState, ISectionDefinition, LinesInput } from './fields';

// The options of an application as the editor shows them, and the forms that are more than fields: the tabs of the
// application and the options of a branch rule both use them

export const general: ISectionDefinition[] = [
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
export const health: ISectionDefinition[] = [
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
    { title: 'Logs', note: 'The output of the commands left running (fire_and_forget), kept in a file next to the session', fields: [
        { path: 'logs.rotate_size', label: 'Start the file over at', kind: 'num', def: 5, unit: 'MB', help: 'The part before is kept next to it, so at most twice this on disk. Taken at once. -1: never.' },
        { path: 'logs.exit_lines', label: 'Lines kept when one fails', kind: 'num', def: 1000, help: 'Its last lines (and where a Go crash began), when it exits by itself with a status other than 0 or is stopped by the health check. -1: none.' },
        { path: 'logs.exit_retention', label: 'Kept for', kind: 'num', def: 14, unit: 'days' },
    ] },
];
export const requests: ISectionDefinition[] = [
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
export const helper: ISectionDefinition = { title: 'Helper', note: 'Injected into the HTML pages of the sessions', fields: [
    { path: 'helper.position', label: 'Position', kind: 'choice', def: 'bottom-left',
        options: [['bottom-left', 'Bottom left'], ['bottom-right', 'Bottom right'], ['top-left', 'Top left'], ['top-right', 'Top right']] },
    { path: 'helper.activity', label: 'Activity', kind: 'choice', def: 'off',
        options: [['off', 'Off'], ['ring', 'Ring only'], ['expand', 'Expand: the ring and a line']],
        help: 'What the helper shows while a new commit of the branch builds, starts or waits to be switched to: nothing more, a ring of light around its dot (the line on hover), or the ring and a line that unfolds by itself.' },
    { path: 'helper.injection.always', label: 'Into fragments too', kind: 'bool', def: false, help: 'HTML responses without a <body>, wrapped in one. Pages with a <body> always get it.' },
    { path: 'helper.injection.only', label: 'Fragments of these paths', kind: 'lines', def: [], example: '^/partials/', help: 'The same, only where the path matches one of these regexes, one a line.' },
] };
/** With runtime: kubernetes, above the commands: the release that is the session */
export const kubernetes: ISectionDefinition[] = [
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
export const runtimes: [string, string][] = [
    ['shell', 'The commands run on this host: they build the application and start it.'],
    ['kubernetes', 'Each session is a Helm release in a namespace of its own; Polo installs it, waits for it, and proxies to a service.'],
];
/** Above the commands: the repository manifest comes before them */
export const repository: ISectionDefinition = { title: 'Repository manifest', note: 'The polo.yaml of the application’s folder', fields: [
    { path: 'repository_configuration', label: 'Take its manifest', kind: 'bool', def: true, help:
        'The repository manifest, the polo.yaml of the application’s folder (the first of the paths, else the root), at the commit of each session, comes before these options: its commands, health check, startup, target, ports, forwards, headers, helper and ignored changes. The commands here run for the commits without one.' },
] };
/** Below the commands */
export const ports: ISectionDefinition = { title: 'Ports', note: 'What {{port}}, {{port2}}… pick from', fields: [
    { path: 'port.except', label: 'Never pick', kind: 'ints', def: [], example: '5432, 6379', help: 'Ports in use on this machine that Polo should leave alone.' },
] };
export const checkout: ISectionDefinition[] = [
    { title: 'Paths', note: 'For monorepos: only what the sessions need', fields: [
        { path: 'paths', label: 'Folders', kind: 'lines', defText: 'the whole repository', example: 'apps/web', help:
            'One a line, from the root of the repository. The sessions get them with the files at the root and in the folders above; a watched branch is built again only for the commits that change something there.' },
    ] },
    { title: 'Ignored changes', note: 'What a watched branch is not built again for', fields: [
        { path: 'watch_ignore', label: 'Files', kind: 'lines', defText: 'none', example: '*.md', help:
            'Patterns as in a .gitignore at the root of the repository, one a line: *.md, docs/, /CHANGELOG.md, !docs/api.md. A new commit of a watched branch that changes only these files (or files outside the paths) leaves its session as it is; it can still be built by hand. The repository manifest (polo.yaml) may set its own, which replaces these; a change of the manifest always builds.' },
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

/**
 * Replace is how a new commit of a watched branch replaces its session (recycle.replace); for a branch rule
 * (rule), what the application says is what it inherits, and a choice is written even when it is the same
 */
export const Replace = ({ state, rule }: { state: IFormState; rule?: { watched: boolean; inherited: string } }) => {
    const own = get(state.draft, 'recycle.replace');
    const inherited = rule?.inherited ?? 'overlap';
    const current = own ?? inherited;
    const watched = rule ? rule.watched : Array.isArray(state.draft?.branches) && state.draft.branches.some((b: TConfigurationValue) => b?.watch);
    return <div className="ap-replace">
        <div className="ap-field-text">
            <span className="ap-field-label">Replacing a session</span>
            <span className="ap-field-key">recycle.replace</span>
            <span className="ap-field-help">{rule
                ? watched ? 'When a branch of this rule gets a new commit.' : 'This rule watches no branch: nothing is replaced.'
                : `When a watched branch gets a new commit.${watched ? '' : ' No rule watches a branch: nothing is replaced.'}`}</span>
            {rule && own !== undefined && <span className="ap-field-default">
                <button type="button" className="ap-reset" onClick={() => state.change('recycle.replace', undefined)}>Use the application’s ({inherited})</button></span>}
        </div>
        <div className="ap-replace-options" role="radiogroup">
            {replaces.map(([key, text]) => <button key={key} type="button" role="radio" aria-checked={current === key}
                className={`ap-replace-option ${current === key ? '--on' : ''} ${rule && own === undefined ? '--inherited' : ''}`}
                onClick={() => state.change('recycle.replace', !rule && key === 'overlap' ? undefined : key)}>
                <span className="ap-radio" />
                <span className="ap-replace-text"><span className="mono">{key}
                    {rule ? key === inherited && <small> the application’s</small> : key === 'overlap' && <small> default</small>}</span><span>{text}</span></span>
            </button>)}
        </div>
    </div>;
};

/** WarmupURLs are the requests of the warmup, one after the other */
export const WarmupURLs = ({ state }: { state: IFormState }) => {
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
export const Forwards = ({ state, note = 'Checked in order, before the target' }: { state: IFormState; note?: string }) => {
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
        <div className="ap-section-head"><h2>Forwards</h2><span>{note}</span></div>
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
