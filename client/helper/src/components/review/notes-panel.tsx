import { INote } from '@polo/common/api/notes';
import { IAPISession } from '@polo/common/api/session';
import { useClipboard } from '@polo/common/components/hooks/use-clipboard';
import React, { useEffect, useRef, useState } from 'react';
import { Icon, TIconName } from '../icons';
import { findElement } from './describe';
import { ago, authorName, commitText, notesMarkdown, onThisPage, pathOf, shortCommit } from './format';
import { TNotes } from './use-notes';

/** The note to open once its page is loaded (a note of another page was picked in the list) */
export const pendingNoteKey = 'polo-helper-note';

/**
 * useLocated finds the elements of the notes of this page, again every second and a half
 * while reviewing (the page renders, navigates, changes)
 */
export function useLocated(notes: INote[], active: boolean) {
    const [located, setLocated] = useState<Map<string, Element>>(() => new Map());
    useEffect(() => {
        if (!active) {
            setLocated(l => l.size ? new Map() : l);
            return;
        }
        const locate = () => {
            setLocated(previous => {
                const next = new Map<string, Element>();
                for (const note of notes) {
                    if (!onThisPage(note)) continue;
                    const known = previous.get(note.id);
                    const el = known?.isConnected ? known : findElement(note.element);
                    if (el) next.set(note.id, el);
                }
                const same = next.size === previous.size && [...next].every(([id, el]) => previous.get(id) === el);
                return same ? previous : next;
            });
        };
        locate();
        const interval = setInterval(locate, 1500);
        return () => clearInterval(interval);
    }, [notes, active]);
    return located;
}

type TProps = {
    notes  : TNotes;
    located: Map<string, Element>;
    session: IAPISession;
    current: string | null;
    open   : (id: string) => void;
};

type TItem = { note: INote; status?: { icon: TIconName; text: string; tone: 'old' | 'gone' | 'ok' } };

/** NotesPanel lists the notes of the branch: those of this commit first, then the others */
export const NotesPanel = ({ notes, located, session, current, open }: TProps) => {
    const [tab, setTab] = useState<'open' | 'resolved'>('open');
    const [copied, setCopied] = useState(false);
    const copiedTimeout = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const copy = useClipboard();
    useEffect(() => () => clearTimeout(copiedTimeout.current), []);

    const openNotes = notes.notes.filter(n => !n.resolved);
    const resolved = notes.notes.filter(n => n.resolved);

    const item = (note: INote): TItem => {
        if (note.resolved) {
            return { note, status: { icon: 'check', text: `Resolved${note.resolvedBy ? ` by ${note.resolvedBy}` : ''}${note.resolvedAt ? ` · ${ago(note.resolvedAt)}` : ''}`, tone: 'ok' } };
        }
        if (!onThisPage(note)) {
            return { note, status: { icon: 'page', text: `On ${pathOf(note.page.url)}${note.behind !== 0 ? ` · left on ${shortCommit(note.commitID)}` : ''}`, tone: 'gone' } };
        }
        if (!located.has(note.id)) {
            return { note, status: { icon: 'unlink', text: note.behind === 0 ? 'Its element is not on the page now' : `Element not on this commit · left on ${shortCommit(note.commitID)}`, tone: 'gone' } };
        }
        return note.behind === 0 ? { note } : { note, status: { icon: 'commit', text: commitText(note), tone: 'old' } };
    };

    const sections: { title?: string; items: TItem[] }[] = tab === 'open'
        ? [
            { items: openNotes.filter(n => onThisPage(n) && n.behind === 0).map(item) },
            { title: 'From earlier commits', items: openNotes.filter(n => onThisPage(n) && n.behind !== 0).map(item) },
            { title: 'On other pages', items: openNotes.filter(n => !onThisPage(n)).map(item) },
        ]
        : [{ items: resolved.map(item) }];

    const go = (note: INote) => {
        if (onThisPage(note)) {
            const el = located.get(note.id) ?? findElement(note.element);
            if (el) {
                const r = el.getBoundingClientRect();
                if (r.bottom < 0 || r.top > innerHeight) el.scrollIntoView({ block: 'center', behavior: 'smooth' });
            }
            open(note.id);
            return;
        }
        try {
            sessionStorage.setItem(pendingNoteKey, note.id);
        } catch {
            // The list opens on the other page without the note
        }
        location.href = note.page.url;
    };

    const copyMarkdown = () => {
        copy(notesMarkdown(openNotes, session.checkout, session.commitID));
        clearTimeout(copiedTimeout.current);
        setCopied(true);
        copiedTimeout.current = setTimeout(() => setCopied(false), 1600);
    };

    const list = tab === 'open' ? openNotes : resolved;
    return <div className="notes" role="dialog" aria-label="Review notes">
        <div className="tabs">
            {([['open', 'Open', openNotes.length], ['resolved', 'Resolved', resolved.length]] as const).map(([key, label, count]) =>
                <button key={key} className={`tab-button ${tab === key ? '--on' : ''}`} onClick={() => setTab(key)}>{label}<span className="count">{count}</span></button>)}
            <button className={`text-button copy ${copied ? '--ok' : ''}`} onClick={copyMarkdown} disabled={!openNotes.length}
                title="Copy the open notes as Markdown, for an issue or a pull request">
                <Icon name={copied ? 'check' : 'markdown'} />{copied ? 'Copied' : 'Copy'}
            </button>
        </div>
        <div className="list">
            {sections.filter(s => s.items.length).map((section, i) => <React.Fragment key={i}>
                {section.title && <span className="section">{section.title}</span>}
                {section.items.map(({ note, status }) =>
                    <button key={note.id} className={`item ${current === note.id ? '--current' : ''}`} onClick={() => go(note)}>
                        <span className={`pin-badge ${note.resolved ? '--resolved' : note.behind !== 0 ? '--old' : ''}`}>{note.number}</span>
                        <span className="item-body">
                            <span className={`text ${note.text ? '' : '--image'}`}>{note.text || 'An image'}</span>
                            <span className="meta">{note.images?.length ? <><Icon name="photo" />{note.images.length} · </> : null}{authorName(note.author)} · {ago(note.createdAt)} · {note.element.label}</span>
                            {status && <span className={`status --${status.tone}`}><Icon name={status.icon} />{status.text}</span>}
                        </span>
                    </button>)}
            </React.Fragment>)}
            {!list.length && <span className="empty">{tab === 'open' ? 'No open notes. Click anything on the page to add one.' : 'Nothing resolved yet.'}</span>}
        </div>
    </div>;
};
