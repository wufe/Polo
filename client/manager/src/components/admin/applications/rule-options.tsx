import React, { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { unwrap } from '@polo/common/api/common';
import { TConfigurationValue } from '@polo/common/api/configuration';
import { retrieveAccessAPI } from '@polo/common/api/users';
import { IconFilter, IconInfoCircle, IconLock, IconX } from '../../home/icons';
import { CommandsTab } from './commands-tab';
import { get, set } from './draft';
import { IFieldDefinition, IFormState, ISectionDefinition, Section } from './fields';
import { checkout, Forwards, general, health, helper, ports, Replace, repository, requests } from './sections';

// A branch rule may set the shared options for the checkouts it matches (docs/configuration.md, "Branches"):
// each one it sets replaces the application's, an empty one keeps it; roles go role by role

type TRule = Record<string, TConfigurationValue>;
type TArea = 'run' | 'requests' | 'health' | 'checkout' | 'roles';

const isObject = (value: unknown): value is Record<string, TConfigurationValue> =>
    typeof value === 'object' && value !== null && !Array.isArray(value);

/** merge is the values one over the other, mappings key by key, anything else replaced; '' is a string left unset (Go's zero) */
const merge = (under: TConfigurationValue, over: TConfigurationValue): TConfigurationValue => {
    if (isObject(under) && isObject(over)) {
        return Object.fromEntries([...new Set([...Object.keys(under), ...Object.keys(over)])].map(key => [key, merge(under[key], over[key])]));
    }
    return over === undefined || over === null || over === '' ? under : over;
};

const all = [...general, ...health, ...requests, helper, ports, repository, ...checkout];
/** The application's field of a path, as a rule shows it: nothing required, what it leaves out comes from the application */
const field = (path: string, help?: string): IFieldDefinition => {
    const of = all.flatMap(s => s.fields).find(f => f.path === path)!;
    return { ...of, def: undefined, defText: undefined, required: false, example: undefined, help: help ?? of.help };
};
const section = (title: string, note: string | undefined, fields: IFieldDefinition[]): ISectionDefinition => ({ title, note, fields });

const sections: Partial<Record<TArea, ISectionDefinition[]>> = {
    requests: [
        section('Requests', 'What its sessions get', [field('target'), field('host'), field('preserve_host')]),
        section('Headers', 'A list it sets replaces the application’s', ['headers.replace', 'headers.add', 'headers.set', 'headers.del'].map(path => field(path))),
    ],
    health: [
        section('Health check', 'Option by option', health[0].fields.map(f => field(f.path))),
        section('Startup', undefined, [field('startup.retries'), field('startup.timeout')]),
        section('Sessions', undefined, [field('recycle.inactivity_timeout')]),
    ],
    checkout: [
        section('Repository', undefined, [
            field('remote', 'Its sessions are cloned from it; the branches and commits Polo knows still come from the application’s remote.'),
            field('disable_terminal_prompt'), field('recurse_submodules'),
        ]),
    ],
};
const helperOfRule = section('Helper', undefined, [
    field('helper.position'),
    field('helper.activity'),
    field('helper.injection.always', 'Only On changes something: a rule cannot turn it off.'),
    field('helper.injection.only'),
]);
const portsOfRule = section('Ports', undefined, [field('port.except')]);
const repositoryOfRule = section('Repository manifest', undefined, [field('repository_configuration', 'Off: its sessions leave out the repository manifest (polo.yaml).')]);

/** The keys a rule sets for each area, as its first level writes them */
const areaKeys: Record<TArea, string[]> = {
    run     : ['commands', 'port', 'repository_configuration'],
    requests: ['target', 'host', 'preserve_host', 'headers', 'forwards', 'helper'],
    health  : ['healthcheck', 'startup', 'recycle'],
    checkout: ['remote', 'disable_terminal_prompt', 'recurse_submodules'],
    roles   : ['roles'],
};
const areas: { key: TArea; label: string }[] = [
    { key: 'run', label: 'Run' }, { key: 'requests', label: 'Requests' }, { key: 'health', label: 'Health & lifecycle' },
    { key: 'checkout', label: 'Checkout' }, { key: 'roles', label: 'Roles' },
];
/** What a rule may write but a branch does not take (accepted, not applied) */
const ignoredOf = (rule: TRule) => [
    ...Object.keys(rule).filter(key => !['test', 'main', 'watch'].includes(key) && !Object.values(areaKeys).flat().includes(key)),
    ...(get(rule, 'commands.clean') !== undefined ? ['commands.clean'] : []),
];

/** setsIn is how many options of an area a rule sets */
const setsIn = (rule: TRule, area: TArea) => area === 'roles'
    ? Object.keys(isObject(rule.roles) ? rule.roles : {}).length
    : areaKeys[area].filter(key => rule[key] !== undefined && !(key === 'commands' && Object.keys(rule.commands ?? {}).every(g => g === 'clean'))).length;

/**
 * RuleOptions are the options a branch rule sets for itself, next to what its branches take from the application:
 * the application's draft (application) over Polo's defaults (defaults)
 */
export const RuleOptions = ({ index, rule, saved, application, defaults, name, change, close }: {
    index: number; rule: TRule; saved: TRule | undefined; application: TConfigurationValue; defaults: TConfigurationValue; name: string;
    change: (rule: TRule) => void; close: () => void;
}) => {
    const first = areas.find(a => setsIn(rule, a.key) > 0)?.key ?? 'run';
    const [area, setArea] = useState<TArea>(first);
    const [onlyOwn, setOnlyOwn] = useState(false);
    const builtIn = all.flatMap(s => s.fields).reduce<TConfigurationValue>((value, f) => f.def !== undefined ? set(value, f.path, f.def) : value, {});
    const { branches: _, ...own } = isObject(application) ? application : {};
    const state: IFormState = {
        draft   : rule,
        saved   : saved ?? {},
        defaults: merge(merge(builtIn, defaults), own),
        change  : (path, value) => change(set(rule, path, value) as TRule),
        origin  : { label: 'Application’s', reset: 'Use the application’s' },
    };
    const ignored = ignoredOf(rule);
    const test = typeof rule.test === 'string' ? rule.test : '';
    return <section className="ap-rule-options" id={`rule-options-${index}`}>
        <div className="ap-rule-options-head">
            <span className="ap-rule-index">{String(index + 1).padStart(2, '0')}</span>
            <h2>Its own options</h2>
            <span className="mono ap-rule-options-test">{test || '(no test)'}</span>
            <button type="button" className={`ap-only ${onlyOwn ? '--on' : ''}`} onClick={() => setOnlyOwn(!onlyOwn)} aria-pressed={onlyOwn}>
                <IconFilter className="icon" />Only what it sets</button>
            <button type="button" className="ad-square" title="Close" onClick={close}><IconX className="icon" /></button>
        </div>
        <span className="ap-field-help">For the branches it matches, what it sets replaces the application’s; what it leaves empty they take from the application.</span>
        {ignored.length > 0 && <div className="ap-rule-hint">
            <IconInfoCircle className="icon" />
            <span>It also sets {ignored.join(', ')}: a branch cannot change {ignored.length === 1 ? 'that' : 'these'}, the application’s apply (see the YAML).</span>
        </div>}
        <div className="ap-subtabs" role="tablist">
            {areas.map(a => <button key={a.key} type="button" role="tab" aria-selected={a.key === area} className={`ap-subtab ${a.key === area ? '--active' : ''}`}
                onClick={() => setArea(a.key)}>{a.label}{setsIn(rule, a.key) > 0 && <small>{setsIn(rule, a.key)}</small>}</button>)}
        </div>
        {area === 'run' && <>
            <Section section={{ title: 'Commands', note: 'A list it sets replaces the application’s', fields: [] }} state={state} onlySet={false}>
                <CommandsTab state={state} kubernetes={get(application, 'runtime') === 'kubernetes'}
                    rule={{ inherited: { start: get(application, 'commands.start') ?? [], stop: get(application, 'commands.stop') ?? [], clean: [] } }} />
            </Section>
            <Section section={portsOfRule} state={state} onlySet={onlyOwn} />
            <Section section={repositoryOfRule} state={state} onlySet={onlyOwn} />
        </>}
        {area === 'requests' && <>
            {sections.requests!.map(s => <Section key={s.title} section={s} state={state} onlySet={onlyOwn} />)}
            <Forwards state={state} note="Its own replace all of the application’s" />
            <Section section={helperOfRule} state={state} onlySet={onlyOwn} />
        </>}
        {area === 'health' && sections.health!.map(s => <Section key={s.title} section={s} state={state} onlySet={onlyOwn}>
            {s.title === 'Sessions' && <Replace state={state} rule={{ watched: !!rule.watch, inherited: get(application, 'recycle.replace') ?? 'overlap' }} />}
        </Section>)}
        {area === 'checkout' && sections.checkout!.map(s => <Section key={s.title} section={s} state={state} onlySet={onlyOwn} />)}
        {area === 'roles' && <RuleRoles rule={rule} name={name} change={(path, value) => state.change(path, value)} />}
    </section>;
};

const capabilities: [string, string][] = [
    ['use', 'Open'], ['watch', 'Watch'], ['helper', 'Helper'], ['logs', 'Logs'], ['build', 'Build'],
    ['read_notes', 'Read notes'], ['write_notes', 'Write notes'], ['reply_notes', 'Reply'], ['resolve_notes', 'Resolve'], ['delete_notes', 'Delete notes'],
];
const configurable: [string, string][] = [['anonymous', 'Anonymous'], ['viewer', 'Viewer'], ['builder', 'Builder']];
// A note is signed by who wrote it: visitors never act on them
const noteActs = ['write_notes', 'reply_notes', 'resolve_notes', 'delete_notes'];

/** RuleRoles are what each role may on the branches of a rule: its own capabilities, or the application's (the Access page) */
const RuleRoles = ({ rule, name, change }: { rule: TRule; name: string; change: (path: string, value: TConfigurationValue) => void }) => {
    const { data: access } = useQuery({ queryKey: ['access'], queryFn: () => unwrap(retrieveAccessAPI()), retry: false });
    const application = access?.applications.find(a => a.name === name);
    return <section className="ap-section">
        <div className="ap-section-head"><h2>Who may do what</h2><span>Role by role; admins may everything, always</span></div>
        {configurable.map(([role, label]) => {
            const own: string[] | undefined = Array.isArray(rule.roles?.[role]) ? rule.roles[role] : undefined;
            const inherited = application?.roles[role]?.capabilities ?? [];
            const has = own ?? inherited;
            const toggle = (capability: string) => change(`roles.${role}`,
                capabilities.map(([key]) => key).filter(key => key === capability ? !has.includes(key) : has.includes(key)));
            return <div key={role} className="ap-field">
                <div className="ap-field-text">
                    <span className="ap-field-label">{label}</span>
                    <span className="ap-field-key">roles.{role}</span>
                    <div className="ap-toggle-row">
                        {/* Its own starts from the application's: not before Polo said what that is */}
                        <button type="button" role="switch" aria-checked={own !== undefined} aria-label={`${label}: its own`} disabled={own === undefined && !application}
                            title={own === undefined && !application ? 'Reading what the application gives it…' : undefined}
                            className={`ap-toggle ${own !== undefined ? '--on' : ''}`} onClick={() => change(`roles.${role}`, own !== undefined ? undefined : [...inherited])}><span /></button>
                        <span className={`ap-state ${own !== undefined ? '' : '--default'}`}>{own !== undefined ? 'Its own' : 'The application’s'}</span>
                    </div>
                </div>
                <div className="ap-field-control">
                    <div className={`ap-caps ${own !== undefined ? '' : '--inherited'}`}>
                        {capabilities.map(([key, text]) => {
                            const locked = role === 'anonymous' && noteActs.includes(key);
                            return <button key={key} type="button" className={`ap-chip ${has.includes(key) ? '--on' : ''}`} aria-pressed={has.includes(key)}
                                disabled={own === undefined || locked} title={locked ? 'A note is signed: visitors never act on them' : undefined}
                                onClick={() => toggle(key)}>{locked && <IconLock className="icon" />}{text}</button>;
                        })}
                    </div>
                    {own !== undefined && own.length === 0 && <span className="ap-field-default">Nothing: on these branches, {label.toLowerCase()} may not even open the sessions.</span>}
                </div>
            </div>;
        })}
    </section>;
};
