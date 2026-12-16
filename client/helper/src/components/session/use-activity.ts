import { APIRequestFailReason, APIRequestResult } from '@polo/common/api/common';
import { retrieveSessionStatusAPI } from '@polo/common/api/session';
import { ISessionActivity } from '@polo/common/state/types';
import { useEffect, useRef, useState } from 'react';

/** What the helper shows of the session replacing its own (helper.activity) */
export type THelperActivityMode = 'off' | 'ring' | 'expand';

export const readActivityMode = (value: string | null): THelperActivityMode =>
    value === 'ring' || value === 'expand' ? value : 'off';

/** While these happen, the bloom ring turns around the mark */
export const busyKinds: ISessionActivity['kind'][] = ['building', 'starting', 'switching'];

/** How often the helper asks, while something happens and while nothing does */
const busyPoll = 2000;
const idlePoll = 8000;

const same = (a: ISessionActivity | null, b: ISessionActivity | null) =>
    a === b || (!!a && !!b && a.kind === b.kind && a.commitID === b.commitID && a.session === b.session &&
        a.step === b.step && a.command === b.command);

/**
 * useActivity follows what the session replacing this one does (helper.activity: not off):
 * the session status says it, and the seconds since it started go on between two answers.
 * Its session stopped (recycle.replace: stop_first), a visitor may not ask anymore: the page
 * itself says when the new one serves (a request that is not a browser's gets a 503 while it
 * starts)
 */
export function useActivity(uuid: string, mode: THelperActivityMode) {
    const [activity, setActivity] = useState<ISessionActivity | null>(null);
    const [seconds, setSeconds] = useState(0);
    const current = useRef<ISessionActivity | null>(null);
    const busy = !!activity && busyKinds.includes(activity.kind);

    useEffect(() => {
        if (mode === 'off') return;
        let cancelled = false;
        let timeout: ReturnType<typeof setTimeout> | undefined;
        const take = (next: ISessionActivity | null) => {
            const kept = same(current.current, next) ? current.current : next;
            current.current = kept;
            setActivity(kept);
            if (next) setSeconds(next.seconds);
        };
        const poll = async () => {
            const status = await retrieveSessionStatusAPI(uuid);
            if (cancelled) return;
            if (status.result === APIRequestResult.SUCCEEDED) {
                take(status.payload.activity ?? null);
            } else if (current.current?.kind === 'switching') {
                try {
                    const page = await fetch(location.href, { method: 'HEAD', headers: { Accept: '*/*' }, cache: 'no-store' });
                    if (!cancelled && page.status !== 503) take({ ...current.current, kind: 'live' });
                } catch {
                    // Not yet
                }
            } else if (status.reason === APIRequestFailReason.NOT_FOUND) {
                take(null);
            }
            if (cancelled) return;
            timeout = setTimeout(poll, current.current && busyKinds.includes(current.current.kind) ? busyPoll : idlePoll);
        };
        poll();
        return () => {
            cancelled = true;
            clearTimeout(timeout);
        };
    }, [uuid, mode]);

    useEffect(() => {
        if (!busy) return;
        const interval = setInterval(() => setSeconds(s => s + 1), 1000);
        return () => clearInterval(interval);
    }, [busy]);

    return { activity: mode === 'off' ? null : activity, seconds };
}
