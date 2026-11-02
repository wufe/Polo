import { APIPayload, APIRequestFailReason, APIRequestResult } from '@polo/common/api/common';
import { addSessionNoteAPI, deleteNoteAPI, INote, replyToNoteAPI, resolveNoteAPI, retrieveSessionNotesAPI, TImageInput, TNoteInput } from '@polo/common/api/notes';
import { useCallback, useEffect, useRef, useState } from 'react';

export type TNotes = {
    /** Polo answered: the viewer signed in (the visitors of public sessions get no notes) */
    available: boolean;
    canWrite : boolean;
    you      : string;
    notes    : INote[];
    refresh  : () => void;
    add      : (note: TNoteInput) => Promise<INote | null>;
    reply    : (id: string, text: string, images?: TImageInput[]) => Promise<boolean>;
    resolve  : (id: string, resolved: boolean) => Promise<boolean>;
    remove   : (id: string) => Promise<boolean>;
};

/**
 * useNotes reads the notes of the session's checkout: once, then every minute (every fifteen
 * seconds while reviewing), and when the page is shown again. Agents resolve them meanwhile.
 */
export function useNotes(uuid: string, reviewing: boolean): TNotes {
    const [state, setState] = useState({ available: false, canWrite: false, you: '', notes: [] as INote[] });
    const unmounted = useRef(false);
    // A visitor (whose role has the helper) is not asked again
    const denied = useRef(false);

    const refresh = useCallback(async () => {
        if (denied.current) return;
        const response = await retrieveSessionNotesAPI(uuid);
        if (unmounted.current) return;
        if (response.result === APIRequestResult.FAILED && response.reason === APIRequestFailReason.UNAUTHORIZED) {
            denied.current = true;
        } else if (response.result === APIRequestResult.SUCCEEDED) {
            const { notes, canWrite, you } = response.payload;
            setState({ available: true, canWrite, you, notes: notes ?? [] });
        }
    }, [uuid]);

    useEffect(() => {
        unmounted.current = false;
        refresh();
        const interval = setInterval(refresh, reviewing ? 15000 : 60000);
        const onVisible = () => document.visibilityState === 'visible' && refresh();
        document.addEventListener('visibilitychange', onVisible);
        return () => {
            clearInterval(interval);
            document.removeEventListener('visibilitychange', onVisible);
        };
    }, [refresh, reviewing]);
    useEffect(() => () => { unmounted.current = true; }, []);

    // A changed note replaces the one known (keeping how far behind it is), then all are read again
    const changed = (response: APIPayload<INote>) => {
        if (response.result !== APIRequestResult.SUCCEEDED) return false;
        const note = response.payload;
        setState(s => ({ ...s, notes: s.notes.map(n => n.id === note.id ? { ...note, behind: n.behind } : n) }));
        refresh();
        return true;
    };

    return {
        ...state,
        refresh,
        add: async note => {
            const response = await addSessionNoteAPI(uuid, note);
            if (response.result !== APIRequestResult.SUCCEEDED) return null;
            const added = { ...response.payload, behind: 0 };
            setState(s => ({ ...s, notes: [...s.notes, added] }));
            return added;
        },
        reply: async (id, text, images) => changed(await replyToNoteAPI(id, text, images)),
        resolve: async (id, resolved) => changed(await resolveNoteAPI(id, resolved)),
        remove: async id => {
            const response = await deleteNoteAPI(id);
            if (response.result !== APIRequestResult.SUCCEEDED) return false;
            setState(s => ({ ...s, notes: s.notes.filter(n => n.id !== id) }));
            return true;
        },
    };
}
