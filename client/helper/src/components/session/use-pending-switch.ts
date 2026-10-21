import { APIRequestResult } from '@polo/common/api/common';
import { IAPISession, retrieveSessionAPI, retrieveSessionStatusAPI } from '@polo/common/api/session';
import { useEffect, useState } from 'react';

/** How often the helper asks whether a new commit waits for a switch */
const pendingPoll = 10000;

/**
 * usePendingSwitch tells whether a new commit of this session's branch is built and waits for a
 * builder to switch to it (recycle.replace: confirm), and which: the session that would replace
 * this one. Builders only (enabled): nobody else may switch.
 */
export function usePendingSwitch(uuid: string, enabled: boolean): IAPISession | null {
    const [pendingUUID, setPendingUUID] = useState<string | null>(null);
    const [pending, setPending] = useState<IAPISession | null>(null);

    useEffect(() => {
        if (!enabled) return;
        let cancelled = false;
        let timeout: ReturnType<typeof setTimeout> | undefined;
        const poll = async () => {
            const status = await retrieveSessionStatusAPI(uuid);
            if (cancelled) return;
            if (status.result === APIRequestResult.SUCCEEDED) setPendingUUID(status.payload.pendingReplacement || null);
            timeout = setTimeout(poll, pendingPoll);
        };
        poll();
        return () => {
            cancelled = true;
            clearTimeout(timeout);
        };
    }, [uuid, enabled]);

    // What the waiting session is: its commit
    useEffect(() => {
        if (!pendingUUID) {
            setPending(null);
            return;
        }
        let cancelled = false;
        retrieveSessionAPI(pendingUUID).then(response => {
            if (!cancelled) setPending(response.result === APIRequestResult.SUCCEEDED ? response.payload : null);
        });
        return () => { cancelled = true; };
    }, [pendingUUID]);

    return pending;
}
