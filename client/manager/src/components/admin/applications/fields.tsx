import React, { useEffect, useState } from 'react';
import { TConfigurationValue } from '@polo/common/api/configuration';
import { get, same } from './draft';

/** A field of a form tab: an option of the configuration, by its path */
export interface IFieldDefinition {
    path     : string;
    label    : string;
    /**
     * list: strings, written in one input separated by commas; lines: strings, one a line; ints: whole numbers,
     * separated by commas; pairs: a mapping, a key=value a line; block: a text of several lines; choice: one of
     * options; secret: a secret the API shows masked, sent only when a new one is typed
     */
    kind     : 'bool' | 'num' | 'text' | 'list' | 'lines' | 'ints' | 'pairs' | 'block' | 'choice' | 'secret';
    /** What Polo uses when the file leaves it out (the API's defaults when not given) */
    def?     : TConfigurationValue;
    /** How the default reads when it is not a value (the whole repository) */
    defText? : string;
    help?    : string;
    /** Shown in an empty input whose default is nothing */
    example? : string;
    unit?    : string;
    required?: boolean;
    /** The values of a choice, with their labels */
    options? : [string, string][];
    /** Dimmed: it does nothing as the rest is set (the health check's options, when it is off) */
    dim?     : boolean;
}

export interface ISectionDefinition {
    title  : string;
    note?  : string;
    fields : IFieldDefinition[];
}

/** The draft of an application, what its file writes, and what Polo uses for what it leaves out */
export interface IFormState {
    draft   : TConfigurationValue;
    saved   : TConfigurationValue;
    defaults: TConfigurationValue;
    change  : (path: string, value: TConfigurationValue) => void;
    /** Where what it leaves out comes from, when not Polo's defaults (a branch rule: the application) */
    origin? : { label: string; reset: string };
}

/** How a secret comes from the API: masked (a ${ENV_VAR} comes as written) */
const masked = '***';

const shown = (value: TConfigurationValue, unit?: string) =>
    value === true ? 'on' : value === false ? 'off' : value === undefined || value === null || value === '' ? '—'
        : Array.isArray(value) ? value.join(', ') || 'none' : `${value}${unit ? ` ${unit}` : ''}`;

/** A text read as a value and back: what the typed inputs show and give */
interface ITextForm {
    write: (value: TConfigurationValue) => string;
    /** undefined: nothing, the key is unset */
    read : (text: string) => TConfigurationValue;
}

const items = (text: string, separator: string | RegExp) => text.split(separator).map(item => item.trim()).filter(Boolean);
const orNothing = <T,>(list: T[]) => list.length ? list : undefined;

const textForms: Partial<Record<IFieldDefinition['kind'], ITextForm>> = {
    list : { write: value => (Array.isArray(value) ? value : []).join(', '), read: text => orNothing(items(text, ',')) },
    lines: { write: value => (Array.isArray(value) ? value : []).join('\n'), read: text => orNothing(items(text, '\n')) },
    ints : {
        write: value => (Array.isArray(value) ? value : []).join(', '),
        read : text => orNothing(items(text, ',').map(Number).filter(n => Number.isInteger(n))),
    },
    pairs: {
        write: value => value && typeof value === 'object' && !Array.isArray(value)
            ? Object.entries(value).map(([key, item]) => `${key}=${item}`).join('\n') : '',
        read : text => {
            const pairs = items(text, '\n').filter(line => line.indexOf('=') > 0)
                .map(line => [line.slice(0, line.indexOf('=')).trim(), line.slice(line.indexOf('=') + 1).trim()]);
            return pairs.length ? Object.fromEntries(pairs) : undefined;
        },
    },
    block: { write: value => typeof value === 'string' ? value : '', read: text => text.trim() ? text : undefined },
};

/** TypedInput keeps what is typed (a comma, an empty line being written) and gives the value it reads; empty is unset */
const TypedInput = ({ form, value, placeholder, label, area, onChange }: {
    form: ITextForm; value: TConfigurationValue; placeholder: string; label: string; area: boolean; onChange: (value: TConfigurationValue) => void;
}) => {
    const [text, setText] = useState(form.write(value));
    // A change from elsewhere (Use default, Discard) shows the value again
    useEffect(() => {
        if (!same(form.read(text), value)) setText(form.write(value));
    }, [JSON.stringify(value)]);
    const change = (next: string) => {
        setText(next);
        onChange(form.read(next));
    };
    return area
        ? <textarea className="ad-input ap-text ap-area" value={text} spellCheck={false} aria-label={label} placeholder={placeholder}
            rows={Math.min(Math.max(text.split('\n').length + 1, 3), 14)} onChange={e => change(e.target.value)} />
        : <input className="ad-input ap-text" value={text} spellCheck={false} aria-label={label} placeholder={placeholder}
            onChange={e => change(e.target.value)} />;
};

/** LinesInput is a list of strings, one a line, for the forms that are not a field (the headers of a forward) */
export const LinesInput = ({ value, label, placeholder, onChange }: {
    value: TConfigurationValue; label: string; placeholder?: string; onChange: (value: TConfigurationValue) => void;
}) => <TypedInput form={textForms.lines!} value={value} label={label} placeholder={placeholder ?? ''} area onChange={onChange} />;

/**
 * SecretInput shows a saved secret as hidden (the API sends it masked, and refuses it back masked): typing
 * replaces it, emptying the input keeps it. A ${ENV_VAR} shows as written: it names the secret
 */
const SecretInput = ({ value, saved, label, onChange }: {
    value: TConfigurationValue; saved: TConfigurationValue; label: string; onChange: (value: TConfigurationValue) => void;
}) => {
    const hidden = saved === masked;
    const text = value === masked ? '' : value ?? '';
    return <input className="ad-input ap-text" type={text && !String(text).startsWith('${') ? 'password' : 'text'} value={text}
        autoComplete="new-password" spellCheck={false} aria-label={label}
        placeholder={hidden ? 'Saved, hidden: type a new one to replace it' : '${ENV_VAR}'}
        onChange={e => onChange(e.target.value === '' ? (hidden ? masked : undefined) : e.target.value)} />;
};

/** defaultOf is what Polo uses for a field the file leaves out */
export const defaultOf = (field: IFieldDefinition, defaults: TConfigurationValue) => field.def !== undefined ? field.def : get(defaults, field.path);

/** Field is a row of a form: what the option is, its control, and where its value comes from */
export const Field = ({ field, state }: { field: IFieldDefinition; state: IFormState }) => {
    const value = get(state.draft, field.path);
    const isSet = value !== undefined;
    const def = defaultOf(field, state.defaults);
    const changed = !same(value, get(state.saved, field.path));
    const set = (next: TConfigurationValue) => state.change(field.path, next);
    const form = textForms[field.kind];
    const origin = state.origin ?? { label: 'Default', reset: 'Use default' };
    let control: React.ReactNode;
    if (field.kind === 'bool') {
        const on = Boolean(isSet ? value : def);
        control = <div className="ap-toggle-row">
            <button type="button" role="switch" aria-checked={on} aria-label={field.label}
                className={`ap-toggle ${on ? '--on' : ''} ${isSet ? '' : '--default'}`} onClick={() => set(!on)}><span /></button>
            <span className={`ap-state ${isSet ? '' : '--default'}`}>{on ? 'On' : 'Off'}{isSet ? '' : ` · ${origin.label.toLowerCase()}`}</span>
        </div>;
    } else if (field.kind === 'num') {
        control = <div className="ap-num-row">
            <input className="ad-input ap-num" type="number" value={isSet ? value : ''} placeholder={def === undefined || def === null ? '' : String(def)}
                aria-label={field.label} onChange={e => set(e.target.value === '' ? undefined : Number(e.target.value))} />
            {field.unit && <span className="ap-unit">{field.unit}</span>}
        </div>;
    } else if (field.kind === 'choice') {
        const current = String(isSet ? value : def ?? '');
        const options = field.options!.some(([option]) => option === current) ? field.options! : [...field.options!, [current, current] as [string, string]];
        // An option '' is the default when it depends on where Polo runs (kubernetes.expose.mode): choosing it unsets the key
        control = <select className="ad-select ap-select" value={current} aria-label={field.label} onChange={e => set(e.target.value === '' ? undefined : e.target.value)}>
            {options.map(([option, label]) => <option key={option} value={option}>{label}</option>)}
        </select>;
    } else if (field.kind === 'secret') {
        control = <SecretInput value={value} saved={get(state.saved, field.path)} label={field.label} onChange={set} />;
    } else if (form) {
        const placeholder = Array.isArray(def) && def.length ? form.write(def) : field.example ?? '';
        control = <TypedInput form={form} value={value} label={field.label} placeholder={placeholder}
            area={field.kind === 'lines' || field.kind === 'pairs' || field.kind === 'block'} onChange={set} />;
    } else {
        control = <input className="ad-input ap-text" value={isSet ? value ?? '' : ''} spellCheck={false} aria-label={field.label}
            placeholder={def === undefined || def === null || def === '' ? field.example ?? '' : String(def)}
            onChange={e => set(e.target.value === '' && !field.required ? undefined : e.target.value)} />;
    }
    return <div className={`ap-field ${field.dim ? '--dim' : ''}`}>
        <div className="ap-field-text">
            <span className="ap-field-label">{field.label}{changed && <span className="ap-changed" title="Changed, not saved" />}</span>
            <span className="ap-field-key">{field.path}</span>
            {field.help && <span className="ap-field-help">{field.help}</span>}
        </div>
        <div className="ap-field-control">
            {control}
            <div className="ap-field-default">
                {field.required
                    ? <span>Required</span>
                    : isSet
                        ? <><span>{origin.label}: {field.defText ?? shown(def, field.unit)}</span>
                            <button type="button" className="ap-reset" onClick={() => set(undefined)}>{origin.reset}</button></>
                        : <span>{origin.label}{field.defText ? `: ${field.defText}` : ''}</span>}
            </div>
        </div>
    </div>;
};

/** Section is a group of fields with its title; onlySet keeps the fields the file sets (or the draft changed) */
export const Section = ({ section, state, onlySet, children }: {
    section: ISectionDefinition; state: IFormState; onlySet: boolean; children?: React.ReactNode;
}) => {
    const fields = onlySet
        ? section.fields.filter(f => get(state.draft, f.path) !== undefined || !same(get(state.draft, f.path), get(state.saved, f.path)))
        : section.fields;
    return <section className="ap-section">
        <div className="ap-section-head">
            <h2>{section.title}</h2>
            {section.note && <span>{section.note}</span>}
        </div>
        {fields.map(field => <Field key={field.path} field={field} state={state} />)}
        {fields.length === 0 && !children && <span className="ap-section-empty">Nothing set here: every option has its default.</span>}
        {children}
    </section>;
};
