import { request } from './common';

/** The element a note is attached to, as the helper saw it (see pkg/models/note.go) */
export interface INoteElement {
    label     : string;
    selector  : string;
    path      : string;
    tag       : string;
    text?     : string;
    attributes?: Record<string, string>;
    html?     : string;
    rect      : { x: number; y: number; width: number; height: number };
    components?: string[];
    source?   : string;
}

export interface INotePage {
    url     : string;
    title?  : string;
    viewport: { width: number; height: number };
}

export interface INoteReply {
    author   : string;
    text     : string;
    createdAt: string;
    agent?   : boolean;
}

export interface INote {
    id         : string;
    number     : number;
    application: string;
    checkout   : string;
    commitID   : string;
    session    : string;
    text       : string;
    author     : string;
    createdAt  : string;
    page       : INotePage;
    element    : INoteElement;
    replies    : INoteReply[];
    resolved   : boolean;
    resolvedAt?: string;
    resolvedBy?: string;
    /** Commits from the note's commit to the session's: 0 the same, -1 unknown */
    behind     : number;
}

export interface ISessionNotes {
    notes   : INote[];
    canWrite: boolean;
    /** The name the notes of the viewer get (empty without global.auth) */
    you     : string;
}

export type TNoteInput = Pick<INote, 'text' | 'page' | 'element'>;

export function retrieveSessionNotesAPI(uuid: string) {
    return request<ISessionNotes>('GET', `/_polo_/api/session/${uuid}/notes`);
}

export function addSessionNoteAPI(uuid: string, note: TNoteInput) {
    return request<INote>('POST', `/_polo_/api/session/${uuid}/notes`, note);
}

export function replyToNoteAPI(id: string, text: string) {
    return request<INote>('POST', `/_polo_/api/notes/${id}/replies`, { text });
}

export function resolveNoteAPI(id: string, resolved: boolean) {
    return request<INote>('PATCH', `/_polo_/api/notes/${id}`, { resolved });
}

export function deleteNoteAPI(id: string) {
    return request<void>('DELETE', `/_polo_/api/notes/${id}`);
}
