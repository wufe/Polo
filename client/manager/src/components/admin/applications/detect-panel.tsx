import React, { useEffect, useState } from 'react';
import { APIRequestResult } from '@polo/common/api/common';
import { detectAPI, IDetection, IPreset, IRepositoryFile, TConfigurationValue } from '@polo/common/api/configuration';
import { IconAlertCircle, IconAlertTriangle, IconCheck, IconCopy, IconFileText, IconInfoCircle, IconLoader2, IconRefresh, IconWand, IconX } from '../../home/icons';
import { showToast } from '../../home/toast';
import { get } from './draft';
import { IFormState } from './fields';

// Detect reads a branch of the application's remote (Polo keeps a clone of it for that: nothing
// runs): the polo.yaml of its folder, which the sessions take over these options, and the presets
// its files suggest. A preset goes into the draft; Save keeps it.

/** mainTest is the test of the draft's main branch rule */
const mainTest = (draft: TConfigurationValue): string | undefined => {
    const rules = get(draft, 'branches');
    if (!Array.isArray(rules)) return undefined;
    return rules.find((rule: TConfigurationValue) => rule?.main)?.test;
};

/** apply puts a preset into the draft: its commands whole, its health check and startup option by option */
const apply = (state: IFormState, preset: IPreset) => {
    const { commands, healthcheck, startup } = preset.configuration ?? {};
    state.change('commands', { ...(get(state.draft, 'commands') ?? {}), start: commands?.start ?? [], stop: commands?.stop ?? [] });
    for (const [key, value] of Object.entries(healthcheck ?? {})) state.change(`healthcheck.${key}`, value);
    for (const [key, value] of Object.entries(startup ?? {})) state.change(`startup.${key}`, value);
};

const copy = (text: string, what: string) => {
    navigator.clipboard?.writeText(text);
    showToast({ icon: IconCopy, color: '#8fc79c', text: `${what} copied.` });
};

interface IDetectPanelProps {
    state: IFormState;
    /** name is the saved application's (its credentials stay on Polo) */
    name?: string;
    /** paths replace the draft's (a template's are placeholders) */
    paths?: string[];
    onClose: () => void;
    /** onUsed follows a preset into the draft (to the Run tab) */
    onUsed: () => void;
}

export const DetectPanel = ({ state, name, paths: pathsOf, onClose, onUsed }: IDetectPanelProps) => {
    const [busy, setBusy] = useState(false);
    const [result, setResult] = useState<IDetection>();
    const [error, setError] = useState<string>();
    const [shown, setShown] = useState(false);
    const remote = String(get(state.draft, 'remote') ?? '').trim();
    const paths = pathsOf ?? get(state.draft, 'paths');

    const run = async (branch?: string) => {
        setBusy(true);
        setError(undefined);
        const response = await detectAPI({
            application: name, remote,
            credentials: { username: get(state.draft, 'credentials.username'), password: get(state.draft, 'credentials.password') },
            paths: Array.isArray(paths) ? paths.map(String) : [], branch, main: mainTest(state.draft),
        });
        setBusy(false);
        if (response.result !== APIRequestResult.SUCCEEDED) {
            setError(response.reason ?? 'Polo could not read the remote: its log says why.');
            return;
        }
        setResult(response.payload);
    };
    // The first reading opens with the panel
    useEffect(() => {
        if (remote) run();
    }, []);

    const off = get(state.draft, 'repository_configuration') === false;
    return <section className="ap-detect" aria-label="Detect">
        <div className="ap-detect-head">
            <IconWand className="icon" />
            <h2>Detect</h2>
            <span>Reads the remote at a branch: nothing runs, nothing is saved until you do</span>
            <div className="ap-detect-tools">
                {result && result.branches.length > 0 && <select className="ad-select" value={result.branch} disabled={busy}
                    aria-label="Branch" onChange={event => run(event.target.value)}>
                    {result.branches.map(branch => <option key={branch} value={branch}>{branch}</option>)}
                </select>}
                <button type="button" className="ad-btn" onClick={() => run(result?.branch)} disabled={busy || !remote}>
                    {busy ? <IconLoader2 className="icon ap-spin" /> : <IconRefresh className="icon" />}Again</button>
                <button type="button" className="ad-btn ap-detect-close" onClick={onClose} aria-label="Close"><IconX className="icon" /></button>
            </div>
        </div>
        {!remote && <div className="ap-detect-empty">Write the remote first, in General.</div>}
        {busy && !result && <div className="ap-detect-empty"><IconLoader2 className="icon ap-spin" />Reading <span className="mono">{remote}</span>… the first time Polo clones it.</div>}
        {error && <div className="ap-detect-notice --error"><IconAlertCircle className="icon" /><span>{error}</span></div>}
        {result && <>
            <div className="ap-detect-where">
                <span className="mono">{result.branch || 'no branch'}</span>
                {result.commit && <span className="mono">{result.commit.slice(0, 8)}</span>}
                <span className="mono">{result.folder || 'the root'}</span>
                {!result.found && <span className="ap-detect-missing">this branch has no such folder</span>}
            </div>
            {result.repositoryFile && <RepositoryFile file={result.repositoryFile} branch={result.branch} off={off} shown={shown} toggle={() => setShown(!shown)} />}
            {result.found && <div className="ap-detect-presets">
                <h3>Suggested from its files</h3>
                {result.presets.length === 0 && <span className="ap-section-empty">
                    Nothing Polo recognises in {result.folder || 'the root'}: write the commands in Run.</span>}
                {result.presets.map((preset, i) => <Preset key={preset.id} preset={preset} first={i === 0}
                    use={() => {
                        apply(state, preset);
                        showToast({ icon: IconCheck, color: '#8fc79c', text: `${preset.title}: in the draft. Save to keep it.` });
                        onUsed();
                    }} />)}
            </div>}
        </>}
    </section>;
};

/** RepositoryFile is the repository manifest, the polo.yaml of the folder: it comes before what the page sets */
const RepositoryFile = ({ file, branch, off, shown, toggle }: { file: IRepositoryFile; branch: string; off: boolean; shown: boolean; toggle: () => void }) => {
    const lines = file.content.replace(/\n$/, '').split('\n');
    let notice: React.ReactNode;
    if (file.ignored) {
        notice = <div className="ap-detect-notice --info"><IconInfoCircle className="icon" />
            <span><b className="mono">{file.path}</b> is a configuration of Polo itself (global:, applications:): the sessions leave it out.</span></div>;
    } else if (off) {
        notice = <div className="ap-detect-notice --info"><IconInfoCircle className="icon" />
            <span><b className="mono">{file.path}</b> is on {branch}, and this application leaves it out (Take its manifest, in Run, is off).</span></div>;
    } else if (file.error) {
        notice = <div className="ap-detect-notice --error"><IconAlertCircle className="icon" />
            <span><b className="mono">{file.path}</b> on {branch} comes first, but a session fails on it: {file.error}. The commands here do not run in its place.</span></div>;
    } else {
        notice = <div className="ap-detect-notice --warning"><IconAlertTriangle className="icon" />
            <span>The remote’s <b className="mono">{file.path}</b> on {branch} comes first: the sessions take its commands, health check and the rest it sets over this page’s.
                The commands here run only for the commits without it.</span></div>;
    }
    return <div className="ap-detect-file">
        {notice}
        {file.warnings.map((warning, i) => <div key={i} className="ap-detect-warning"><IconAlertTriangle className="icon" /><span>{warning}</span></div>)}
        {file.leftOut.length > 0 && <div className="ap-detect-warning"><IconInfoCircle className="icon" /><span>{file.leftOut.join(', ')}: left out, {file.path} comes first.</span></div>}
        <button type="button" className="ap-reset" onClick={toggle}>{shown ? 'Hide it' : 'Show it'}</button>
        {shown && <div className="ap-yaml">
            <div className="ap-yaml-head">
                <span className="mono"><IconFileText className="icon" /> {file.path} · {branch}</span>
                <span className="ap-yaml-saved">In the repository</span>
                <button type="button" className="ad-btn" onClick={() => copy(file.content, file.path)}><IconCopy className="icon" />Copy</button>
            </div>
            <pre className="ap-yaml-code">{lines.map((line, i) => <span key={i} className="ap-yaml-line"><span className="ap-yaml-number">{i + 1}</span>{line}{'\n'}</span>)}</pre>
        </div>}
    </div>;
};

/** Preset is a way to build and run it, with what suggests it */
const Preset = ({ preset, first, use }: { preset: IPreset; first: boolean; use: () => void }) => {
    const start: TConfigurationValue[] = preset.configuration?.commands?.start ?? [];
    const stop: TConfigurationValue[] = preset.configuration?.commands?.stop ?? [];
    return <div className={`ap-preset ${first ? '--first' : ''}`}>
        <div className="ap-preset-text">
            <span className="ap-preset-title">{preset.title}{first && <small>most likely</small>}</span>
            <span className="ap-preset-description">{preset.description}</span>
            <span className="ap-preset-evidence">{preset.evidence.map((e, i) => <code key={i}>{e}</code>)}</span>
            {preset.assumes && <span className="ap-preset-assumes">Takes for granted: {preset.assumes}.</span>}
        </div>
        <ol className="ap-preset-commands">
            {start.map((command, i) => <li key={`s${i}`}>
                <span className="mono">{command.command}</span>
                {command.fire_and_forget && <small>in the background</small>}
                {command.working_dir && <small className="mono">{command.working_dir}</small>}
            </li>)}
            {stop.length > 0 && <li className="ap-preset-stop"><small>on stop</small><span className="mono">{stop.map((c: TConfigurationValue) => c.command).join(' ; ')}</span></li>}
        </ol>
        <div className="ap-preset-actions">
            <button type="button" className="ad-btn ap-preset-use" onClick={use}><IconCheck className="icon" />Use</button>
            <button type="button" className="ad-btn" onClick={() => copy(preset.repositoryFile, 'The polo.yaml')}
                title="The same commands, run from the folder, as a repository manifest (polo.yaml)"><IconCopy className="icon" />Copy as polo.yaml</button>
        </div>
    </div>;
};
