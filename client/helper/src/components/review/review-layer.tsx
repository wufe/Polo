import { INote, INoteElement, INoteImage, noteImageURL } from '@polo/common/api/notes';
import { IAPISession } from '@polo/common/api/session';
import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Icon } from '../icons';
import { describeElement, labelOf, pickTarget } from './describe';
import { ago, authorName, avatarColor, commitText, initial } from './format';
import { usePasted } from './images';
import { NoteRail } from './note-rail';
import { TNotes } from './use-notes';

/** What the review is on: a new note on an element, or the thread of a note */
export type TSelection = { element: Element; description: INoteElement } | { note: string } | null;

type TProps = {
    notes    : TNotes;
    located  : Map<string, Element>;
    session  : IAPISession;
    selection: TSelection;
    select   : (selection: TSelection) => void;
    /** The list of the notes is open: no hint */
    quiet    : boolean;
    /** The helper's host: what happens in it is the helper's */
    host     : () => Element | undefined;
};

type TBox = { top: number; left: number; width: number; height: number };

const boxOf = (el: Element): TBox => {
    const r = el.getBoundingClientRect();
    return { top: r.top, left: r.left, width: r.width, height: r.height };
};

const clamp = (value: number, min: number, max: number) => Math.max(min, Math.min(value, Math.max(min, max)));

/** A popover next to a box: below it, above it when there is no room, inside the window */
const placeNear = (box: TBox | null, width: number, height: number) => {
    if (!box) return { top: 72, left: clamp((innerWidth - width) / 2, 12, innerWidth - width - 12) };
    let top = box.top + box.height + 10;
    if (top + height > innerHeight - 12) top = box.top - height - 10;
    return { top: clamp(top, 12, innerHeight - height - 12), left: clamp(box.left, 12, innerWidth - width - 12) };
};

// The page's clicks stop there while reviewing: the helper takes them
const blockedEvents = ['pointerdown', 'pointerup', 'mousedown', 'mouseup', 'click', 'dblclick', 'auxclick'];

/** useTick draws the layer again when the page scrolls, resizes, or changes under it */
function useTick() {
    const [, setTick] = useState(0);
    useEffect(() => {
        let frame = 0;
        const bump = () => {
            if (!frame) frame = requestAnimationFrame(() => { frame = 0; setTick(t => t + 1); });
        };
        window.addEventListener('scroll', bump, { capture: true, passive: true });
        window.addEventListener('resize', bump);
        const interval = setInterval(bump, 300);
        return () => {
            cancelAnimationFrame(frame);
            window.removeEventListener('scroll', bump, { capture: true });
            window.removeEventListener('resize', bump);
            clearInterval(interval);
        };
    }, []);
}

// Typing in the helper must not reach the page's shortcuts
const keepKeys = (onEscape: () => void) => ({
    onKeyDown: (e: React.KeyboardEvent) => {
        e.stopPropagation();
        if (e.key === 'Escape') onEscape();
    },
    onKeyUp: (e: React.KeyboardEvent) => e.stopPropagation(),
    onKeyPress: (e: React.KeyboardEvent) => e.stopPropagation(),
});

/**
 * ReviewLayer is the review mode over the page (design: Polo Review Notes): the page stops
 * reacting to clicks, the element under the pointer is outlined and named, a click on it opens
 * a new note, and the notes of this page sit as numbered pins on their elements.
 */
export const ReviewLayer = ({ notes, located, session, selection, select, quiet, host }: TProps) => {
    const [hover, setHover] = useState<Element | null>(null);
    const hoverRef = useRef<Element | null>(null);
    useTick();

    const composing = selection && 'element' in selection ? selection : null;
    const thread = selection && 'note' in selection ? notes.notes.find(n => n.id === selection.note) : undefined;

    // The page's pointer, taken over
    useEffect(() => {
        const inHelper = (e: Event) => {
            const h = host();
            return !!h && e.composedPath().includes(h);
        };
        const block = (e: Event) => {
            if (inHelper(e)) return;
            e.preventDefault();
            e.stopImmediatePropagation();
            if (e.type !== 'click') return;
            const el = pickTarget(e.target);
            select(el && notes.canWrite ? { element: el, description: describeElement(el) } : null);
            hoverRef.current = null;
            setHover(null);
        };
        const move = (e: PointerEvent) => {
            const el = inHelper(e) ? null : pickTarget(e.target);
            if (el !== hoverRef.current) {
                hoverRef.current = el;
                setHover(el);
            }
        };
        const leave = () => {
            hoverRef.current = null;
            setHover(null);
        };
        blockedEvents.forEach(type => window.addEventListener(type, block, true));
        window.addEventListener('pointermove', move, true);
        document.documentElement.addEventListener('mouseleave', leave);
        // The crosshair over the page (the helper keeps its own cursors)
        const style = document.createElement('style');
        style.textContent = 'html.polo-reviewing, html.polo-reviewing *:not(#polo-session-helper) { cursor: crosshair !important; }';
        document.head.append(style);
        document.documentElement.classList.add('polo-reviewing');
        return () => {
            blockedEvents.forEach(type => window.removeEventListener(type, block, true));
            window.removeEventListener('pointermove', move, true);
            document.documentElement.removeEventListener('mouseleave', leave);
            document.documentElement.classList.remove('polo-reviewing');
            style.remove();
        };
    }, [notes.canWrite, select]);

    const hoverLabel = useMemo(() => hover && labelOf(hover), [hover]);
    const hoverBox = hover && !selection ? boxOf(hover) : null;
    const threadElement = thread && located.get(thread.id);
    const selectedBox = composing ? boxOf(composing.element) : threadElement ? boxOf(threadElement) : null;

    // The pins: the open notes of this page whose element is here, on its top right corner
    const pins = notes.notes.filter(n => !n.resolved && located.has(n.id)).flatMap(note => {
        const box = boxOf(located.get(note.id)!);
        if (box.top + box.height < 0 || box.top > innerHeight || (box.width === 0 && box.height === 0)) return [];
        return [{ note, top: clamp(box.top - 14, 4, innerHeight - 28), left: clamp(box.left + box.width - 10, 4, innerWidth - 28) }];
    });

    // Under the helper: the outlines, the hint and the pins; over it, the popovers
    return <><div className="review">
        {hoverBox && <>
            <span className="outline" style={{ top: hoverBox.top - 2, left: hoverBox.left - 2, width: hoverBox.width + 4, height: hoverBox.height + 4 }} />
            <span className="outline-tag" style={{ top: hoverBox.top - 21 < 2 ? hoverBox.top + 3 : hoverBox.top - 21, left: clamp(hoverBox.left - 2, 2, innerWidth - 240) }}>{hoverLabel}</span>
        </>}
        {selectedBox && <span className="outline --selected" style={{ top: selectedBox.top - 2, left: selectedBox.left - 2, width: selectedBox.width + 4, height: selectedBox.height + 4 }} />}

        {pins.map(({ note, top, left }) =>
            <button key={note.id} className={`pin ${note.behind !== 0 ? '--old' : ''} ${thread?.id === note.id ? '--active' : ''}`} style={{ top, left }}
                onClick={() => select(thread?.id === note.id ? null : { note: note.id })}
                title={note.behind !== 0 ? commitText(note) : note.text} aria-label={`Note ${note.number}`}>{note.number}</button>)}

        <NoteRail notes={notes.notes} located={located} active={thread?.id ?? null} go={(note, el) => {
            el.scrollIntoView({ block: 'center', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
            select({ note: note.id });
        }} />

        {!selection && !hover && !quiet && <div className="hint" role="status">
            <Icon name="pointer" />Click anything to leave a note<span className="keys">Esc to stop</span>
        </div>}
    </div>
    <div className="review --over">
        {composing && <Composer key={composing.description.selector} notes={notes} session={session} target={composing.element}
            description={composing.description} close={() => select(null)} />}
        {thread && <Thread key={thread.id} note={thread} notes={notes} box={threadElement ? boxOf(threadElement) : null} close={() => select(null)} />}
    </div></>;
};

const Avatar = ({ name, agent = false, small = false }: { name: string; agent?: boolean; small?: boolean }) =>
    <span className={`avatar ${small ? '--small' : ''}`} style={{ background: avatarColor(name, agent) }} aria-hidden="true">{initial(authorName(name))}</span>;

/** Pasted shows the images pasted so far (compressing, compressed, refused), each with a way out */
const Pasted = ({ pasted }: { pasted: ReturnType<typeof usePasted> }) => {
    if (!pasted.images.length && !pasted.error) return null;
    return <div className="pasted">
        {pasted.images.map(image => <span key={image.key} className={`thumb ${image.error ? '--failed' : image.preview ? '' : '--busy'}`}
            title={image.error ?? (image.width ? `${image.width}×${image.height} · ${Math.ceil(image.blob!.size / 1024)} KB` : 'Compressing…')}>
            {image.preview ? <img src={image.preview} alt="Pasted image" /> : <Icon name="photo" />}
            <button className="remove" onClick={() => pasted.remove(image.key)} title="Remove the image" aria-label="Remove the image"><Icon name="close" /></button>
        </span>)}
        {pasted.error && <span className="error">{pasted.error}</span>}
        {pasted.images.find(i => i.error) && <span className="error">{pasted.images.find(i => i.error)!.error}: not sent</span>}
    </div>;
};

/** Images shows the images of a message, each opening whole in a new tab */
const Images = ({ note, images }: { note: string; images?: INoteImage[] }) => images?.length
    ? <div className="images">{images.map(image => <a key={image.id} href={noteImageURL(note, image.id)} target="_blank" rel="noopener"
        title={`${image.width}×${image.height} · open it whole`}>
        <img src={noteImageURL(note, image.id)} alt="Pasted image" loading="lazy" style={{ aspectRatio: `${image.width} / ${image.height}` }} />
    </a>)}</div>
    : null;

/** Composer writes a new note on an element: a text, pasted images, or both */
const Composer = ({ notes, session, target, description, close }: { notes: TNotes; session: IAPISession; target: Element; description: INoteElement; close: () => void }) => {
    const [draft, setDraft] = useState('');
    const [state, setState] = useState<'idle' | 'saving' | 'failed'>('idle');
    const pasted = usePasted();
    const textarea = useRef<HTMLTextAreaElement>(null);
    useLayoutEffect(() => textarea.current?.focus({ preventScroll: true }), []);
    const ready = (draft.trim() !== '' || pasted.count > 0) && !pasted.busy && state !== 'saving';

    const add = async () => {
        if (!ready) return;
        setState('saving');
        const note = await notes.add({
            text: draft.trim(),
            images: await pasted.inputs(),
            page: { url: location.pathname + location.search + location.hash, title: document.title, viewport: { width: innerWidth, height: innerHeight } },
            element: description,
        });
        if (note) close();
        else setState('failed');
    };

    const width = Math.min(330, innerWidth - 24);
    const position = placeNear(target.isConnected ? boxOf(target) : null, width, 170);
    return <div className="popover" style={{ ...position, width }} role="dialog" aria-label="New note" {...keepKeys(close)}>
        <div className="head">
            <Avatar name={notes.you} />
            <span className="title">New note</span>
            <span className="label" title={description.label}>{description.label}</span>
            <button className="icon-button" onClick={close} title="Discard · Esc" aria-label="Discard the note"><Icon name="close" /></button>
        </div>
        <div className="body">
            <textarea ref={textarea} value={draft} rows={3} placeholder="What should change here? Paste a screenshot too."
                onChange={e => { setDraft(e.target.value); if (state === 'failed') setState('idle'); }}
                onPaste={e => { pasted.paste(e); if (state === 'failed') setState('idle'); }}
                onKeyDown={e => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); add(); } }} />
            <Pasted pasted={pasted} />
        </div>
        <div className="foot">
            <span className="commit" title="The note is pinned to this commit"><Icon name="commit" />{session.commitID.slice(0, 7)}</span>
            {state === 'failed' ? <span className="error">Not saved: try again</span> : <span className="keys">⌘↵</span>}
            <button className="primary-button" onClick={add} disabled={!ready}>{state === 'saving' ? 'Adding…' : 'Add note'}</button>
        </div>
    </div>;
};

/** Thread shows a note, its replies, and what can be done with it */
const Thread = ({ note, notes, box, close }: { note: INote; notes: TNotes; box: TBox | null; close: () => void }) => {
    const [reply, setReply] = useState('');
    const [sending, setSending] = useState(false);
    const pasted = usePasted();
    // Deleting asks first (Esc changes its mind before closing the note)
    const [confirming, setConfirming] = useState(false);
    const messages = [{ author: note.author, createdAt: note.createdAt, text: note.text, images: note.images, agent: false }, ...note.replies];
    const sendable = (reply.trim() !== '' || pasted.count > 0) && !pasted.busy;
    const send = async () => {
        if (!sendable || sending) return;
        setSending(true);
        if (await notes.reply(note.id, reply.trim(), await pasted.inputs())) {
            setReply('');
            pasted.clear();
        }
        setSending(false);
    };
    const width = Math.min(340, innerWidth - 24);
    const position = placeNear(box, width, Math.min(200 + messages.reduce((h, m) => h + (m.images?.length ? 150 : 64), 0), 480));
    return <div className="popover --thread" style={{ ...position, width }} role="dialog" aria-label={`Note ${note.number}`} {...keepKeys(confirming ? () => setConfirming(false) : close)}>
        <div className="head --bordered">
            <span className={`pin-badge ${note.resolved ? '--resolved' : note.behind !== 0 ? '--old' : ''}`}>{note.number}</span>
            <span className="label" title={note.element.label}>{note.element.label}</span>
            {notes.canWrite && <>
                <button className={`text-button ${note.resolved ? '' : '--ok'}`} onClick={async () => { if (await notes.resolve(note.id, !note.resolved)) close(); }}
                    title={note.resolved ? 'Open the note again' : 'Mark as resolved'}>
                    <Icon name={note.resolved ? 'reopen' : 'check'} />{note.resolved ? 'Reopen' : 'Resolve'}
                </button>
                <button className={`icon-button --danger ${confirming ? '--on' : ''}`} onClick={() => setConfirming(c => !c)} title="Delete the note" aria-label="Delete the note"><Icon name="trash" /></button>
            </>}
            <button className="icon-button" onClick={close} title="Close · Esc" aria-label="Close"><Icon name="close" /></button>
        </div>
        <div className="messages">
            {messages.map((m, i) => <div key={i} className="message">
                <Avatar name={m.author} agent={m.agent} />
                <div className="content">
                    <div className="meta"><span className="author">{authorName(m.author)}</span>{m.agent && <span className="agent">agent</span>}<span className="when">{ago(m.createdAt)}</span></div>
                    {m.text && <span className="text">{m.text}</span>}
                    <Images note={note.id} images={m.images} />
                </div>
            </div>)}
        </div>
        <div className={`commit-line ${note.behind !== 0 ? '--old' : ''}`}><Icon name="commit" />{commitText(note)}{!box && ' · its element is not on the page'}</div>
        {notes.canWrite && confirming && <div className="confirm" role="alertdialog" aria-label="Delete the note">
            <span className="title">Delete this note{note.replies.length ? ' and its replies' : ''}?</span>
            <button className="text-button" onClick={() => setConfirming(false)} autoFocus>Keep</button>
            <button className="danger-button" onClick={async () => { if (await notes.remove(note.id)) close(); }}>Delete</button>
        </div>}
        {notes.canWrite && !confirming && <div className="reply">
            <Pasted pasted={pasted} />
            <div className="reply-row">
                <input value={reply} onChange={e => setReply(e.target.value)} onPaste={pasted.paste} placeholder="Reply, or paste an image"
                    onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); send(); } }} />
                <button className={`send ${sendable ? '--ready' : ''}`} onClick={send} title="Send the reply" aria-label="Send the reply"><Icon name="send" /></button>
            </div>
        </div>}
    </div>;
};
