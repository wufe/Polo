import React, { useEffect, useRef, useState } from 'react';
import { APIRequestResult } from '@polo/common/api/common';
import { IConfiguredApplication, ISubApplicationCandidate, ISubApplicationsTest, testSubApplicationsAPI, TConfigurationValue } from '@polo/common/api/configuration';
import { IconAlertCircle, IconAlertTriangle, IconArrowRight, IconInfoCircle, IconLoader2, IconRefresh, IconSitemap, IconTrash } from '../../home/icons';
import { get } from './draft';
import { IFormState, ISectionDefinition, Section } from './fields';

// Sub-applications: an application with sub_applications is a template, which Polo never serves; it makes an
// application of each folder of its branch that the pattern matches, the pattern's groups written where the
// template says ${…}. The tester reads the branch as the draft says, before anything is saved.

const folders: ISectionDefinition = { title: 'Folders', note: 'Each folder the pattern matches is an application', fields: [
    { path: 'sub_applications.pattern', label: 'Pattern', kind: 'text', required: true, example: '^apps/(?P<app>[^/]+)$',
        help: 'A regex on the paths of the folders, from the root. Its groups are ${1}, ${2}… and ${app} for (?P<app>…); ${folder} is the whole folder.' },
    { path: 'sub_applications.exclude', label: 'Leave out', kind: 'lines', def: [], example: '^apps/legacy$',
        help: 'Regexes of folders the pattern matches but that make no application, one a line.' },
    { path: 'sub_applications.branch', label: 'Branch', kind: 'text', defText: 'the main rule’s, else the remote’s HEAD',
        help: 'Where Polo looks for the folders: a folder that appears there makes its application, one gone takes it away.' },
    { path: 'sub_applications.name', label: 'Name', kind: 'text', required: true, example: 'web - ${app}',
        help: 'Of each sub-application. Names must differ: a name another application has is left out, and said.' },
] };

/** The draft parts the tester reads: it tries again when one changes */
const tried = (draft: TConfigurationValue) => JSON.stringify([get(draft, 'remote'), get(draft, 'credentials'), get(draft, 'sub_applications'),
    get(draft, 'default_hosts'), get(draft, 'paths'), get(draft, 'branches'), get(draft, 'commands')]);

/** placeholders are the groups a row shows: the named ones, else the numbered ones (${folder} is the folder column) */
const placeholders = (captures: Record<string, string>): [string, string][] => {
    const named = Object.keys(captures).filter(key => !/^\d+$/.test(key) && key !== 'folder');
    const keys = named.length ? named : Object.keys(captures).filter(key => /^\d+$/.test(key) && key !== '0').sort();
    return keys.map(key => [key, captures[key]]);
};

const states: Record<ISubApplicationCandidate['state'], string> = { new: 'loads on Save', loaded: 'running', taken: 'left out', error: 'cannot be built' };

interface ISubApplicationsTabProps {
    state: IFormState;
    /** name is the saved application's (its secrets stay on Polo) */
    name?: string;
    /** listed is what Polo made of the saved template */
    listed?: IConfiguredApplication;
    go: (to: string) => void;
}

export const SubApplicationsTab = ({ state, name, listed, go }: ISubApplicationsTabProps) => {
    const sub = get(state.draft, 'sub_applications');
    if (!sub) {
        return <section className="ap-section">
            <div className="ap-section-head"><h2>Sub-applications</h2><span>One application per folder of the repository</span></div>
            <div className="ap-sub-off">
                <IconSitemap className="icon" />
                <div>
                    <p>A monorepo of applications that build and run alike (guides, services, examples) can be one template: Polo makes an application
                        of each folder a pattern matches, named after it, on hosts of its own, and follows the folders as they come and go.</p>
                    <p>The application then is the template: Polo no longer serves it (what it runs now keeps running until Polo restarts). Its options,
                        with <code>{'${…}'}</code> placeholders, are each sub-application’s.</p>
                    <button type="button" className="ad-btn" onClick={() => state.change('sub_applications', {
                        pattern: '^apps/(?P<app>[^/]+)$',
                        name: `${get(state.draft, 'name') || 'app'} - \${app}`,
                    })}><IconSitemap className="icon" />Make sub-applications of its folders</button>
                </div>
            </div>
        </section>;
    }
    return <>
        <div className="ap-detect-notice --info ap-sub-notice"><IconInfoCircle className="icon" />
            <span>A template: Polo never serves it. Its options are each sub-application’s, with the pattern’s groups where they say <code>{'${…}'}</code> (<code>{'${folder}'}</code> is
                the folder, and the paths unless set); a folder’s own options, its roles from the Access page, come over them.</span></div>
        <Section section={folders} state={state} onlySet={false} />
        <Tester state={state} name={name} go={go} />
        {listed?.template && <Made listed={listed} go={go} />}
        <section className="ap-section">
            <div className="ap-section-head"><h2>Back to one application</h2></div>
            <div className="ap-field">
                <div className="ap-field-text">
                    <span className="ap-field-help">Without sub_applications it is an application again, served as itself: its sub-applications go
                        (their sessions stop) when you save. Its <code>{'${…}'}</code> placeholders stay as written.</span>
                </div>
                <div className="ap-field-control">
                    <button type="button" className="ad-btn" onClick={() => state.change('sub_applications', undefined)}>
                        <IconTrash className="icon" />Stop making sub-applications</button>
                </div>
            </div>
        </section>
    </>;
};

/** Tester is what the draft would make of a branch, read now */
const Tester = ({ state, name, go }: { state: IFormState; name?: string; go: (to: string) => void }) => {
    const [result, setResult] = useState<ISubApplicationsTest>();
    const [error, setError] = useState<string>();
    const [busy, setBusy] = useState(false);
    const [branch, setBranch] = useState<string>();
    const latest = useRef(0);
    const key = tried(state.draft);

    const run = async (asked?: string) => {
        const id = ++latest.current;
        setBusy(true);
        const response = await testSubApplicationsAPI(state.draft, name, asked);
        if (id !== latest.current) return;
        setBusy(false);
        if (response.result !== APIRequestResult.SUCCEEDED) {
            setError(response.reason ?? 'Polo could not try it: its log says why.');
            return;
        }
        setError(undefined);
        setResult(response.payload);
    };
    // Again when the draft changes, once the typing stops
    useEffect(() => {
        if (!get(state.draft, 'remote') || !get(state.draft, 'sub_applications.pattern')) return;
        const timer = setTimeout(() => run(branch), 600);
        return () => clearTimeout(timer);
    }, [key, branch]);

    const candidates = result?.candidates ?? [];
    const making = candidates.filter(c => c.state === 'new' || c.state === 'loaded').length;
    return <section className="ap-section">
        <div className="ap-section-head"><h2>Tester</h2><span>The folders of a branch as Polo reads them now, for what this page says: nothing is saved</span></div>
        <div className="ap-tester-tools">
            {result && result.branches.length > 0 && <select className="ad-select" value={result.branch} disabled={busy} aria-label="Branch"
                onChange={event => setBranch(event.target.value)}>
                {result.branches.map(b => <option key={b} value={b}>{b}</option>)}
            </select>}
            <button type="button" className="ad-btn" onClick={() => run(branch)} disabled={busy}>
                {busy ? <IconLoader2 className="icon ap-spin" /> : <IconRefresh className="icon" />}Again</button>
            {result && <span className="ap-tester-summary">
                <span className="mono">{result.commit.slice(0, 8)}</span>
                {result.folders} folders · {candidates.length} match · {making} make an application
                {result.excluded.length > 0 && <> · {result.excluded.length} left out</>}
            </span>}
        </div>
        {error && <div className="ap-detect-notice --error ap-tester-notice"><IconAlertCircle className="icon" /><span>{error}</span></div>}
        {!error && result?.warnings.map((warning, i) => <div key={i} className="ap-detect-notice --warning ap-tester-notice"><IconAlertTriangle className="icon" /><span>{warning}</span></div>)}
        {!result && !error && <span className="ap-section-empty">{busy ? 'Reading the remote… the first time Polo clones it.' : 'Write the remote and the pattern.'}</span>}
        {result && candidates.length === 0 && <span className="ap-section-empty">No folder of {result.branch} matches the pattern.</span>}
        {candidates.length > 0 && <div className="ap-tester-table" role="table">
            <div className="ap-tester-row --head" role="row">
                <span role="columnheader">Folder</span><span role="columnheader">Placeholders</span>
                <span role="columnheader">Application</span><span role="columnheader">State</span>
            </div>
            {candidates.map(candidate => <div key={candidate.folder} className={`ap-tester-row --${candidate.state}`} role="row">
                <span className="mono" role="cell">{candidate.folder}</span>
                <span className="ap-tester-captures" role="cell">{placeholders(candidate.captures)
                    .map(([k, v]) => <code key={k}>{`\${${k}}`} = {v}</code>)}</span>
                <span className="ap-tester-app" role="cell">
                    <b>{candidate.name}</b>
                    {candidate.hosts.length > 0 && <span className="mono">{candidate.hosts.join(', ')}</span>}
                </span>
                <span className="ap-tester-state" role="cell">
                    <span className={`ap-state --${candidate.state}`}>{states[candidate.state]}</span>
                    {candidate.error && <small>{candidate.error}</small>}
                    {candidate.warnings.map((w, i) => <small key={i}>{w}</small>)}
                    {candidate.state === 'loaded' && <button type="button" className="ap-reset" onClick={() => go(`/_polo_/admin/access/${encodeURIComponent(candidate.name)}`)}>Its access</button>}
                </span>
            </div>)}
        </div>}
        {result && result.excluded.length > 0 && <span className="ap-tester-excluded">Left out by the patterns of Leave out: <span className="mono">{result.excluded.join(', ')}</span></span>}
    </section>;
};

/** Made is what Polo runs of the saved template */
const Made = ({ listed, go }: { listed: IConfiguredApplication; go: (to: string) => void }) => {
    const template = listed.template!;
    const made = listed.subApplications ?? [];
    return <section className="ap-section">
        <div className="ap-section-head"><h2>Made now</h2><span>
            {template.listedAt ? `From ${template.branch} at ${template.commit.slice(0, 8)}, read ${new Date(template.listedAt).toLocaleTimeString()}` : 'Not read yet'}
        </span></div>
        {template.error && <div className="ap-detect-notice --warning ap-tester-notice"><IconAlertTriangle className="icon" />
            <span>The last reading failed, so the sub-applications stay as they were: {template.error}</span></div>}
        {made.length === 0 && <span className="ap-section-empty">None yet.</span>}
        {made.map(item => <div key={item.folder} className="ap-made">
            <IconSitemap className="icon" />
            <span className="ap-made-name"><b>{item.name}</b><span className="mono">{item.folder}</span></span>
            {item.error ? <span className="ap-state --taken" title={item.error}>left out</span> : item.loaded ? <span className="ap-state --loaded">running</span> : <span className="ap-state --new">loading</span>}
            {item.error && <small className="ap-made-error">{item.error}</small>}
            {item.loaded && <button type="button" className="ad-btn" onClick={() => go(`/_polo_/admin/access/${encodeURIComponent(item.name)}`)}>
                Access<IconArrowRight className="icon" /></button>}
        </div>)}
    </section>;
};
