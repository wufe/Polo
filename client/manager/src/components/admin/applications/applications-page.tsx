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
    IconAlertCircle, IconAlertTriangle, IconArrowRight, IconBrandGit, IconCheck, IconCopy, IconDeviceFloppy, IconFileText, IconFilter,
    IconFolder, IconInfoCircle, IconPlus, IconSitemap, IconWand,
} from '../../home/icons';
import { showToast, Toast } from '../../home/toast';
import { Frame } from '../frame';
import { BranchesTab } from './branches-tab';
import { CommandsTab } from './commands-tab';
import { DetectPanel } from './detect-panel';
import { SubApplicationsTab } from './sub-applications-tab';
import { changes, get, patch, set } from './draft';
import { IFormState, Section } from './fields';
import { checkout, Forwards, general, health, helper, kubernetes, ports, Replace, repository, requests, runtimes, WarmupURLs } from './sections';
import '../../home/home.css';
import '../admin.css';
import './applications.css';

// The tabs follow what an application needs first: what it is and where it answers, how its sessions run, which branches
type TTab = 'general' | 'run' | 'branches' | 'requests' | 'health' | 'checkout' | 'sub' | 'yaml';
const tabs: { key: TTab; label: string }[] = [
    { key: 'general', label: 'General' }, { key: 'run', label: 'Run' }, { key: 'branches', label: 'Branches' }, { key: 'requests', label: 'Requests' },
    { key: 'health', label: 'Health & lifecycle' }, { key: 'checkout', label: 'Checkout' }, { key: 'sub', label: 'Sub-applications' }, { key: 'yaml', label: 'YAML' },
];
/** The tabs' former names, in the links made before */
const renamed: Record<string, TTab> = { commands: 'run', routing: 'requests', repository: 'checkout' };
/** The tabs of fields, where Only what’s set applies */
const forms: TTab[] = ['general', 'run', 'requests', 'health', 'checkout'];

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
    if (application?.template?.error) {
        issues.push({ kind: 'warning', text: `Polo could not read the folders of its branch, so its sub-applications stay as they were: ${application.template.error}`, tab: 'sub' });
    }
    for (const made of application?.subApplications ?? []) {
        if (made.error) issues.push({ kind: 'warning', text: `${made.name} (${made.folder}): ${made.error}`, tab: 'sub' });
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
    // detecting is the application whose Detect panel is open
    const [detecting, setDetecting] = useState<string>();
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
        sub     : listed?.subApplications?.filter(s => s.loaded).length ?? (draft?.sub_applications ? 0 : undefined),
    };
    const template = !!get(draft, 'sub_applications');
    // A template's Detect reads the folder of its first sub-application (its paths are placeholders)
    const detectPaths = template ? listed?.subApplications?.slice(0, 1).map(s => s.folder) ?? [] : undefined;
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
                        const Icon = application.template ? IconSitemap : isFolder(application.remote) ? IconFolder : IconBrandGit;
                        const current = !adding && application.name === name;
                        const made = application.subApplications ?? [];
                        return <React.Fragment key={application.index}>
                            <button type="button" className={`ap-item ${current ? '--active' : ''}`}
                                disabled={!application.name} onClick={() => go(`/_polo_/admin/applications/${encodeURIComponent(application.name)}/${tab}`)}>
                                <Icon className="icon" />
                                <span className="ap-item-text">
                                    <span className="ap-item-name">{application.name || `#${application.index + 1} (no name)`}</span>
                                    <span className="ap-item-sub">{application.template ? `template · ${made.filter(s => s.loaded).length} sub-applications` : short(application.remote)}</span>
                                </span>
                                <span className="ap-item-marks">
                                    {unsaved(application.name) && <span className="ap-changed" title="Unsaved changes" />}
                                    {count > 0 && <span className={`ap-count ${application.error ? '--error' : ''}`} title={[application.error, ...application.warnings].filter(Boolean).join('\n')}>{count}</span>}
                                </span>
                            </button>
                            {made.map(item => <button key={item.folder} type="button" className="ap-item ap-item-made" title={item.error ?? `${item.folder}: made by ${application.name}`}
                                onClick={() => go(`/_polo_/admin/applications/${encodeURIComponent(application.name)}/sub`)}>
                                <span className="ap-item-text">
                                    <span className="ap-item-name">{item.name}</span>
                                    <span className="ap-item-sub">{item.folder}</span>
                                </span>
                                <span className="ap-item-marks">{item.error && <span className="ap-count" title={item.error}>!</span>}</span>
                            </button>)}
                        </React.Fragment>;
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
                            {template && <span className="ap-template-chip"><IconSitemap className="icon" />Template</span>}
                        </div>
                        <h1 className="ap-title">{get(draft, 'name') || (adding ? 'New application' : name)}</h1>
                        <div className="ap-head-row">
                            {get(draft, 'remote') && <span className="ap-remote">{isFolder(get(draft, 'remote')) ? <IconFolder className="icon" /> : <IconBrandGit className="icon" />}{get(draft, 'remote')}</span>}
                            <button type="button" className={`ad-btn ap-detect-button ${detecting === draftKey ? '--on' : ''}`} disabled={!get(draft, 'remote')}
                                title="Reads the remote: the repository manifest (polo.yaml) of the application’s folder, and how its files suggest it builds and runs"
                                onClick={() => setDetecting(detecting === draftKey ? undefined : draftKey)}><IconWand className="icon" />Detect</button>
                        </div>
                    </div>
                    {issues.length > 0 && <div className="ap-issues">
                        {issues.map((issue, i) => <div key={i} className={`ap-issue --${issue.kind}`}>
                            {issue.kind === 'info' ? <IconInfoCircle className="icon" /> : issue.kind === 'error' ? <IconAlertCircle className="icon" /> : <IconAlertTriangle className="icon" />}
                            <span>{issue.text}</span>
                            {issue.tab && issue.tab !== tab && <button type="button" className="ap-issue-go" onClick={() => go(`/_polo_/admin/applications/${encodeURIComponent(name ?? '')}/${issue.tab}`)}>
                                {tabs.find(t => t.key === issue.tab)!.label}<IconArrowRight className="icon" /></button>}
                        </div>)}
                    </div>}
                    {detecting === draftKey && <DetectPanel key={draftKey} state={state} name={adding ? undefined : name} paths={detectPaths} onClose={() => setDetecting(undefined)}
                        onUsed={() => adding ? go(`/_polo_/admin/applications/new/run?add=${encodeURIComponent(adding)}`) : go(`/_polo_/admin/applications/${encodeURIComponent(name ?? '')}/run`)} />}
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
                        <Section section={repository} state={state} onlySet={onlySet} />
                        <Section section={{ title: 'Commands', note: onKubernetes ? 'Optional, on this host, around the release' : 'What the sessions run', fields: [] }}
                            state={state} onlySet={false}>
                            <CommandsTab state={state} kubernetes={onKubernetes} />
                        </Section>
                        <Section section={ports} state={state} onlySet={onlySet} />
                    </>}
                    {tab === 'branches' && <>
                        <BranchesTab state={state} name={name ?? ''} branches={refs.branches} tags={refs.tags}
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
                    {tab === 'sub' && <SubApplicationsTab state={state} name={adding ? undefined : name} listed={listed} go={go} />}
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
