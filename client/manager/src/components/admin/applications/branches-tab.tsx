import React, { useEffect, useState } from 'react';
import { TConfigurationValue } from '@polo/common/api/configuration';
import {
    IconAdjustmentsHorizontal, IconArrowDown, IconArrowUp, IconEye, IconGitBranch, IconHome, IconInfoCircle, IconPlus, IconSearch, IconTag, IconTrash,
} from '../../home/icons';
import { IFormState } from './fields';
import { RuleOptions } from './rule-options';

type TRule = Record<string, TConfigurationValue>;

/** pattern is a rule's test as a regex of the page (null when it is not one) */
const pattern = (test: string) => {
    try {
        return new RegExp(test);
    } catch {
        return null;
    }
};

/** ruleOf is the index of the rule a name gets: the first whose test matches it (-1: none) */
export const ruleOf = (rules: TRule[], name: string) =>
    rules.findIndex(rule => typeof rule.test === 'string' && pattern(rule.test)?.test(name));

const anchored = (test: string) => `${test.startsWith('^') ? '' : '^'}${test}${test.endsWith('$') ? '' : '$'}`;

const two = (n: number) => String(n).padStart(2, '0');

/**
 * BranchesTab is the branch rules of an application (branches: from the top, the first rule a name
 * matches is the one it gets) next to the branches and tags of its remote; under them, the options of
 * the rule opened (RuleOptions)
 */
export const BranchesTab = ({ state, name, branches, tags, fetchInterval }: {
    state: IFormState; name: string; branches: string[]; tags: string[]; fetchInterval: number;
}) => {
    const rules: TRule[] = Array.isArray(state.draft?.branches) ? state.draft.branches : [];
    const saved: TRule[] = Array.isArray(state.saved?.branches) ? state.saved.branches : [];
    const [tried, setTried] = useState('');
    const [open, setOpen] = useState<number | null>(null);
    useEffect(() => {
        if (open !== null) document.getElementById(`rule-options-${open}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }, [open]);
    const write = (next: TRule[]) => state.change('branches', next.length ? next : undefined);
    const update = (i: number, change: TRule) => write(rules.map((rule, j) => {
        if (j !== i) return rule;
        const next = { ...rule, ...change };
        for (const key of Object.keys(change)) if (change[key] === undefined || change[key] === false) delete next[key];
        return next;
    }));
    const move = (i: number, by: number) => {
        const next = rules.slice();
        [next[i], next[i + by]] = [next[i + by], next[i]];
        write(next);
        // The options opened follow their rule
        setOpen(open === i ? i + by : open === i + by ? i : open);
    };
    const remove = (i: number) => {
        write(rules.filter((_, j) => j !== i));
        setOpen(open === i ? null : open !== null && open > i ? open - 1 : open);
    };
    const names = [...branches.map(name => ({ name, tag: false })), ...tags.map(name => ({ name, tag: true }))];
    const shown = tried && !names.some(n => n.name === tried) ? [{ name: tried, tag: false, tried: true }, ...names] : names;
    const filtered = tried ? shown.filter(n => n.name.includes(tried)) : shown;

    return <>
    <div className="ap-columns">
        <div className="ap-column">
            <div className="ap-column-head">
                <h2>Rules</h2>
                <span>From the top: the first rule a name matches is the one it gets</span>
            </div>
            {rules.map((rule, i) => {
                const test = typeof rule.test === 'string' ? rule.test : '';
                const regex = pattern(test);
                const matching = names.filter(n => ruleOf(rules, n.name) === i);
                const all = regex ? names.filter(n => regex.test(n.name)) : [];
                const loose = regex && test && (!test.startsWith('^') || !test.endsWith('$')) && all.length > 1;
                const more = Object.keys(rule).filter(key => !['test', 'main', 'watch'].includes(key));
                return <div key={i} className={`ap-rule ${rule.main ? '--main' : ''} ${rule.watch ? '--watch' : ''}`}>
                    <div className="ap-rule-row">
                        <span className="ap-rule-index">{two(i + 1)}</span>
                        <label className={`ap-rule-test ${regex ? '' : '--invalid'}`}>
                            <span>test</span>
                            <input value={test} spellCheck={false} aria-label={`Rule ${i + 1} test`}
                                onChange={e => update(i, { test: e.target.value })} />
                        </label>
                        <span className="ap-rule-moves">
                            <button type="button" className="ad-square" disabled={i === 0} onClick={() => move(i, -1)} title="Up"><IconArrowUp className="icon" /></button>
                            <button type="button" className="ad-square" disabled={i === rules.length - 1} onClick={() => move(i, 1)} title="Down"><IconArrowDown className="icon" /></button>
                            <button type="button" className="ad-square" onClick={() => remove(i)} title="Delete the rule"><IconTrash className="icon" /></button>
                        </span>
                    </div>
                    <div className="ap-rule-row">
                        <button type="button" className={`ap-chip ${rule.main ? '--on' : ''}`} aria-pressed={!!rule.main}
                            title="Its sessions get the requests no session claims (and permalinks)" onClick={() => update(i, { main: !rule.main })}>
                            <IconHome className="icon" />Main</button>
                        <button type="button" className={`ap-chip ${rule.watch ? '--on' : ''}`} aria-pressed={!!rule.watch}
                            title="Polo builds each new commit of the branches it matches" onClick={() => update(i, { watch: !rule.watch })}>
                            <IconEye className="icon" />Watch</button>
                        <button type="button" className={`ap-chip ap-rule-own ${open === i ? '--open' : ''}`} aria-expanded={open === i}
                            title="What it sets for its branches instead of the application" onClick={() => setOpen(open === i ? null : i)}>
                            <IconAdjustmentsHorizontal className="icon" />Options{more.length > 0 && <small>{more.length}</small>}</button>
                        <span className="ap-rule-count">{regex ? `${matching.length} ${matching.length === 1 ? 'branch' : 'branches'}` : 'not a regex'}</span>
                    </div>
                    {loose && <div className="ap-rule-hint">
                        <IconInfoCircle className="icon" />
                        <span>Not anchored, so it also matches {all.filter(n => n.name !== test).slice(0, 3).map(n => n.name).join(', ')}.</span>
                        <button type="button" className="ap-suggest mono" onClick={() => update(i, { test: anchored(test) })}>{anchored(test)}</button>
                    </div>}
                    {more.length > 0 && <div className="ap-rule-more">Its own: {more.join(', ')}</div>}
                </div>;
            })}
            {rules.length === 0 && <span className="ap-section-empty">No rules: no branch is main or watched.</span>}
            <button type="button" className="ap-add" onClick={() => write([...rules, { test: '' }])}><IconPlus className="icon" />Add rule</button>
        </div>
        <div className="ap-column">
            <div className="ap-column-head">
                <h2>On the remote</h2>
                <span>{names.length} branches and tags · fetched every {fetchInterval}s</span>
            </div>
            <label className="ap-try">
                <IconSearch className="icon" />
                <input value={tried} onChange={e => setTried(e.target.value)} placeholder="Try a branch or tag name" spellCheck={false} />
            </label>
            <div className="ap-refs">
                {filtered.map(n => {
                    const rule = ruleOf(rules, n.name);
                    const Icon = n.tag ? IconTag : IconGitBranch;
                    return <div key={(n.tag ? 't:' : 'b:') + n.name} className={`ap-ref ${rule >= 0 ? '--ruled' : ''}`}>
                        <Icon className="icon" />
                        <span className="ap-ref-name">{n.name}{'tried' in n && <small> · not on the remote</small>}</span>
                        <span className="ap-ref-rule">{rule >= 0 ? `rule ${two(rule + 1)}` : 'no rule'}</span>
                    </div>;
                })}
                {filtered.length === 0 && <span className="ap-section-empty">Nothing on the remote yet.</span>}
            </div>
        </div>
    </div>
    {open !== null && rules[open] && <RuleOptions key={open} index={open} rule={rules[open]} saved={saved[open]} application={state.draft}
        defaults={state.defaults} name={name} change={next => write(rules.map((rule, j) => j === open ? next : rule))} close={() => setOpen(null)} />}
    </>;
};
