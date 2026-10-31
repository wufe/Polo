import React, { useEffect, useState } from 'react';
import { TConfigurationValue } from '@polo/common/api/configuration';
import { get, same } from './draft';

/** A field of a form tab: an option of the configuration, by its path */
export interface IFieldDefinition {
    path     : string;
    label    : string;
    /** list: strings, written in one input separated by commas */
    kind     : 'bool' | 'num' | 'text' | 'list';
    /** What Polo uses when the file leaves it out (the API's defaults when not given) */
    def?     : TConfigurationValue;
    help?    : string;
    /** Shown in an empty input whose default is nothing */
    example? : string;
    unit?    : string;
    required?: boolean;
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
}

const shown = (value: TConfigurationValue, unit?: string) =>
    value === true ? 'on' : value === false ? 'off' : value === undefined || value === null || value === '' ? '—'
        : Array.isArray(value) ? value.join(', ') || 'none' : `${value}${unit ? ` ${unit}` : ''}`;

const items = (text: string) => text.split(',').map(item => item.trim()).filter(Boolean);

/** ListInput keeps what is typed (a comma being written) and gives the list it reads; empty is unset */
const ListInput = ({ value, placeholder, label, onChange }: {
    value: TConfigurationValue; placeholder: string; label: string; onChange: (value: TConfigurationValue) => void;
}) => {
    const list: string[] = Array.isArray(value) ? value.map(String) : [];
    const [text, setText] = useState(list.join(', '));
    // A change from elsewhere (Use default, Discard) shows the list again
    useEffect(() => {
        if (!same(items(text), list)) setText(list.join(', '));
    }, [JSON.stringify(list)]);
    return <input className="ad-input ap-text" value={text} spellCheck={false} aria-label={label} placeholder={placeholder}
        onChange={e => {
            setText(e.target.value);
            const next = items(e.target.value);
            onChange(next.length ? next : undefined);
        }} />;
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
    let control: React.ReactNode;
    if (field.kind === 'bool') {
        const on = Boolean(isSet ? value : def);
        control = <div className="ap-toggle-row">
            <button type="button" role="switch" aria-checked={on} aria-label={field.label}
                className={`ap-toggle ${on ? '--on' : ''} ${isSet ? '' : '--default'}`} onClick={() => set(!on)}><span /></button>
            <span className={`ap-state ${isSet ? '' : '--default'}`}>{on ? 'On' : 'Off'}{isSet ? '' : ' · default'}</span>
        </div>;
    } else if (field.kind === 'num') {
        control = <div className="ap-num-row">
            <input className="ad-input ap-num" type="number" value={isSet ? value : ''} placeholder={def === undefined || def === null ? '' : String(def)}
                aria-label={field.label} onChange={e => set(e.target.value === '' ? undefined : Number(e.target.value))} />
            {field.unit && <span className="ap-unit">{field.unit}</span>}
        </div>;
    } else if (field.kind === 'list') {
        control = <ListInput value={value} label={field.label} placeholder={Array.isArray(def) && def.length ? def.join(', ') : field.example ?? ''} onChange={set} />;
    } else {
        control = <input className="ad-input ap-text" value={isSet ? value ?? '' : ''} spellCheck={false} aria-label={field.label}
            placeholder={def === undefined || def === null ? '' : String(def)}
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
                        ? <><span>Default: {shown(def, field.unit)}</span>
                            <button type="button" className="ap-reset" onClick={() => set(undefined)}>Use default</button></>
                        : <span>Default</span>}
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
