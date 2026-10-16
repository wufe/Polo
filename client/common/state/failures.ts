import { useEffect } from 'react';
import { IStatusView } from './queries';
import { ISession } from './types';

type TFailureCallback = (session: ISession) => void;

// Who wants to know when a session fails (the manager subscribes to the sessions it creates)
const subscriptions = new Map<string, TFailureCallback[]>();
// The unacknowledged failures already seen: each one is published once per page load
const seen = new Set<string>();

/** onSessionFailure calls cb once, when the session shows up among the unacknowledged failures */
export function onSessionFailure(uuid: string, cb: TFailureCallback) {
    subscriptions.set(uuid, [...(subscriptions.get(uuid) ?? []), cb]);
    return () => {
        const remaining = (subscriptions.get(uuid) ?? []).filter(c => c !== cb);
        if (remaining.length) subscriptions.set(uuid, remaining);
        else subscriptions.delete(uuid);
    };
}

/** useFailurePublisher publishes the failures new in status to their subscribers */
export function useFailurePublisher(status: IStatusView | undefined) {
    useEffect(() => {
        if (!status) return;
        for (const session of status.failures.unacknowledged) {
            if (seen.has(session.uuid)) continue;
            seen.add(session.uuid);
            const callbacks = subscriptions.get(session.uuid);
            subscriptions.delete(session.uuid);
            callbacks?.forEach(cb => cb(session));
        }
    }, [status]);
}
