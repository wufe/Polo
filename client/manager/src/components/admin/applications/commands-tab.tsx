import React, { useState } from 'react';
import { TConfigurationValue } from '@polo/common/api/configuration';
import {
    IconAdjustmentsHorizontal, IconArrowDown, IconArrowRight, IconArrowUp, IconPlayerPlay, IconPlayerStop, IconPlus, IconTrash, IconWash, TIcon,
} from '../../home/icons';
import { IFormState } from './fields';

type TCommand = Record<string, TConfigurationValue>;
type TGroup = 'start' | 'stop' | 'clean';

const groups: Record<TGroup, { label: string; icon: TIcon; help: string; empty: string }> = {
    start: { label: 'Start', icon: IconPlayerPlay, help: 'Run one after the other when a session is created: they build the app and start it.', empty: 'Nothing builds or starts this application yet.' },
    stop : { label: 'Stop', icon: IconPlayerStop, help: 'Run when the session goes away: it expired, someone deleted it, or a new commit replaced it.', empty: 'No stop commands. Fine only if a start command runs the server (fire_and_forget).' },
    clean: { label: 'Clean', icon: IconWash, help: 'Run last, after the session stopped or failed, to free what it left behind. Branch rules can’t change these.', empty: 'Nothing to clean up.' },
};
/** With runtime: kubernetes the release is the session: the commands, optional, run on this host around it */
const onKubernetes: Partial<Record<TGroup, { help: string; empty: string }>> = {
    start: { help: 'Optional: run on this host before Polo installs the release (to build an image, say).', empty: 'None: Polo installs the release.' },
    stop : { help: 'Optional: run on this host after Polo uninstalls the release and deletes the namespace.', empty: 'None: Polo uninstalls the release.' },
};

/** The placeholders Polo fills in the commands (docs/configuration.md#placeholders) */
export const placeholders: [string, string][] = [
    ['port', 'A free port picked for the session; the default target proxies to it.'],
    ['port2', 'One more free port, picked the first time a command uses it. Also {{port3}}, {{port4}}…'],
    ['commit', 'The commit the session runs.'],
    ['uuid', 'The UUID of the session.'],
    ['name', 'The alias of the session, like brave_turing.'],
    ['last_output', 'The last line the previous command printed.'],
    ['dns_name', 'The alias as a DNS label, like brave-turing (kubernetes runtime).'],
    ['kubernetes_namespace', 'The namespace of the session (kubernetes runtime).'],
    ['kubernetes_release', 'The Helm release of the session (kubernetes runtime).'],
];
const known = (name: string) => placeholders.some(([p]) => p === name) || /^port\d+$/.test(name);

const used = (command: TCommand) => [...String(command.command ?? '').matchAll(/\{\{\s*([A-Za-z0-9_]+)\s*\}\}/g)].map(m => m[1]);

/**
 * CommandsTab is what the sessions of an application run: start, stop and clean; for a branch rule (rule), the
 * start and stop commands that replace the application's (inherited), an empty list keeping them
 */
export const CommandsTab = ({ state, kubernetes, rule }: {
    state: IFormState; kubernetes: boolean; rule?: { inherited: Record<TGroup, TCommand[]> };
}) => {
    const commands: Record<TGroup, TCommand[]> = {
        start: state.draft?.commands?.start ?? [],
        stop : state.draft?.commands?.stop ?? [],
        clean: state.draft?.commands?.clean ?? [],
    };
    const shown: TGroup[] = rule ? ['start', 'stop'] : ['start', 'stop', 'clean'];
    const [open, setOpen] = useState<string | null>(null);
    const [legend, setLegend] = useState(false);
    const write = (group: TGroup, list: TCommand[]) =>
        state.change(`commands.${group}`, list.length || (group !== 'clean' && !rule) ? list : undefined);
    const update = (group: TGroup, i: number, change: TCommand) => write(group, commands[group].map((command, j) => {
        if (j !== i) return command;
        const next = { ...command, ...change };
        for (const key of Object.keys(change)) {
            const value = change[key];
            if (value === undefined || value === false || value === '' || (Array.isArray(value) && value.length === 0)) delete next[key];
        }
        return next;
    }));
    const move = (group: TGroup, i: number, by: number) => {
        const list = commands[group].slice();
        [list[i], list[i + by]] = [list[i + by], list[i]];
        write(group, list);
        setOpen(open === `${group}:${i}` ? `${group}:${i + by}` : open);
    };
    // A rule's commands may read what the application's set
    const all = [...commands.start, ...commands.stop, ...commands.clean, ...(rule ? [...rule.inherited.start, ...rule.inherited.stop] : [])];
    const outputs = [...new Set(all.map(c => c.output_variable).filter(Boolean) as string[])];
    const unknown = [...new Set(all.flatMap(used).filter(name => !known(name) && !outputs.includes(name)))];

    return <div className="ap-commands">
        <div className="ap-flow">
            {shown.map((group, i) => {
                const { label, icon: Icon } = groups[group];
                return <React.Fragment key={group}>
                    {i === 1 && <span className="ap-flow-link --runs">the session runs</span>}
                    {i === 2 && <IconArrowRight className="icon ap-flow-arrow" />}
                    <a className={`ap-flow-stage --${group}`} href={`#commands-${group}`}><Icon className="icon" />{label}<small>{commands[group].length}</small></a>
                </React.Fragment>;
            })}
        </div>
        <div className="ap-variables">
            <button type="button" className="ap-variable --known" onClick={() => setLegend(!legend)} aria-expanded={legend}>
                <code>{'{{commit}}'}</code> filled by Polo · {placeholders.length}</button>
            {outputs.map(name => <span key={name} className="ap-variable --output"><code>{`{{${name}}}`}</code> set by a command</span>)}
            {unknown.map(name => <span key={name} className="ap-variable --unknown"><code>{`{{${name}}}`}</code> nothing sets it</span>)}
        </div>
        {legend && <div className="ap-legend">
            {placeholders.map(([name, text]) => <span key={name}><code>{`{{${name}}}`}</code>{text}</span>)}
            <span><code>polo[KEY=value]</code>A line a command prints sets {'{{KEY}}'} for the commands after it.</span>
        </div>}
        {shown.map(group => {
            const { label, icon: Icon, help, empty: none } = { ...groups[group], ...(kubernetes ? onKubernetes[group] : {}) };
            const list = commands[group];
            const inherited = rule?.inherited[group].length ?? 0;
            const empty = !rule ? none : inherited
                ? `None of its own: the application’s ${inherited} ${group} command${inherited === 1 ? ' runs' : 's run'}.`
                : `None, as for the application.`;
            return <section key={group} id={`commands-${group}`} className={`ap-group --${group}`}>
                <div className="ap-group-head">
                    <span className="ap-group-icon"><Icon className="icon" /></span>
                    <div>
                        <h2>{label} <span className="ap-field-key">commands.{group}</span></h2>
                        <span className="ap-field-help">{help}</span>
                    </div>
                </div>
                {list.map((command, i) => {
                    const key = `${group}:${i}`;
                    return <div key={i} className="ap-command">
                        <span className="ap-command-index">{i + 1}</span>
                        <div className="ap-command-main">
                            <div className="ap-command-row">
                                <input className="ad-input ap-command-input" value={command.command ?? ''} spellCheck={false}
                                    aria-label={`${label} command ${i + 1}`} onChange={e => update(group, i, { command: e.target.value })} />
                                <span className="ap-rule-moves">
                                    <button type="button" className="ad-square" disabled={i === 0} onClick={() => move(group, i, -1)} title="Up"><IconArrowUp className="icon" /></button>
                                    <button type="button" className="ad-square" disabled={i === list.length - 1} onClick={() => move(group, i, 1)} title="Down"><IconArrowDown className="icon" /></button>
                                    <button type="button" className="ad-square" onClick={() => write(group, list.filter((_, j) => j !== i))} title="Delete the command"><IconTrash className="icon" /></button>
                                </span>
                            </div>
                            <div className="ap-command-tags">
                                {command.output_variable && <span className="ap-variable --output"><IconArrowRight className="icon" /><code>{`{{${command.output_variable}}}`}</code></span>}
                                {command.continue_on_error && <span className="ap-tag">Continue on error</span>}
                                {command.fire_and_forget && <span className="ap-tag">Runs in the background</span>}
                                {command.start_healthchecking && <span className="ap-tag">Health check starts here</span>}
                                {command.working_dir && <span className="ap-tag mono">in {command.working_dir}</span>}
                                {command.timeout > 0 && <span className="ap-tag">{command.timeout}s at most</span>}
                                {command.environment?.length > 0 && <span className="ap-tag">{command.environment.length} variables</span>}
                                <button type="button" className="ap-options" onClick={() => setOpen(open === key ? null : key)} aria-expanded={open === key}>
                                    <IconAdjustmentsHorizontal className="icon" />Options</button>
                            </div>
                            {open === key && <CommandOptions group={group} command={command} change={change => update(group, i, change)} />}
                        </div>
                    </div>;
                })}
                {list.length === 0 && <span className="ap-section-empty">{empty}</span>}
                <button type="button" className="ap-add" onClick={() => { write(group, [...list, { command: '' }]); setOpen(`${group}:${list.length}`); }}>
                    <IconPlus className="icon" />Add a {group} command</button>
            </section>;
        })}
    </div>;
};

/** CommandOptions are the options of a command (commands.*[i]) */
const CommandOptions = ({ group, command, change }: { group: TGroup; command: TCommand; change: (change: TCommand) => void }) => {
    // The variables as typed (an empty line while typing one more), written without the empty ones
    const [environment, setEnvironment] = useState((command.environment ?? []).join('\n'));
    const check = (key: string, label: string, help: string) =>
        <label className="ad-check" title={help}><input type="checkbox" checked={!!command[key]} onChange={e => change({ [key]: e.target.checked })} />
            {label}<span className="mono">{key}</span></label>;
    return <div className="ap-command-options">
        <div className="ap-command-checks">
            {check('continue_on_error', 'Continue on error', 'The next commands run even when this one fails')}
            {group === 'start' && check('fire_and_forget', 'Runs in the background', 'Polo does not wait for it: it stops it with the session')}
            {group === 'start' && check('start_healthchecking', 'Health check starts here', 'The health check starts with this command (recycle.replace: stop_first)')}
        </div>
        <div className="ap-command-fields">
            <label className="ad-field"><span className="ap-field-key">output_variable</span>
                <input className="ad-input" value={command.output_variable ?? ''} spellCheck={false} placeholder="container_id"
                    onChange={e => change({ output_variable: e.target.value })} /></label>
            <label className="ad-field"><span className="ap-field-key">working_dir</span>
                <input className="ad-input" value={command.working_dir ?? ''} spellCheck={false} placeholder="the session's folder"
                    onChange={e => change({ working_dir: e.target.value })} /></label>
            <label className="ad-field"><span className="ap-field-key">timeout (s)</span>
                <input className="ad-input" type="number" value={command.timeout ?? ''} placeholder="none"
                    onChange={e => change({ timeout: e.target.value === '' ? undefined : Number(e.target.value) })} /></label>
        </div>
        <label className="ad-field"><span className="ap-field-key">environment (KEY=value, one a line)</span>
            <textarea className="ad-input ap-env" value={environment} spellCheck={false} onChange={e => {
                setEnvironment(e.target.value);
                change({ environment: e.target.value.split('\n').filter(line => line.trim() !== '') });
            }} /></label>
    </div>;
};
