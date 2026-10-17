import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { APIRequestResult } from '@polo/common/api/common';
import { retrieveLogsAndStatusAPI, retrieveSessionMetricsAPI } from '@polo/common/api/session';
import { ISessionLog, SessionStatus } from '@polo/common/state/types';
import { IPhase, phaseOf } from './model';

export interface IProgress {
    logs   : ISessionLog[];
    metrics: string[];
    status?: SessionStatus;
    phase  : IPhase;
}

type TEntry = {
    progress: IProgress;
    known   : Map<string, ISessionLog>;
    users   : number;
    timer?  : ReturnType<typeof setTimeout>;
    subs    : Set<() => void>;
};

// One poller per building session, shared by the rows and the sheet that show it
const entries = new Map<string, TEntry>();
const keep = 200;

const initial: IProgress = { logs: [], metrics: [], phase: phaseOf([], []) };

function entry(uuid: string) {
    let e = entries.get(uuid);
    if (!e) {
        e = { progress: initial, known: new Map(), users: 0, subs: new Set() };
        entries.set(uuid, e);
    }
    return e;
}

async function poll(uuid: string) {
    const e = entries.get(uuid);
    if (!e || e.users === 0) return;
    const last = Array.from(e.known.keys()).pop();
    const [logs, metrics] = await Promise.all([retrieveLogsAndStatusAPI(uuid, last), retrieveSessionMetricsAPI(uuid)]);
    if (e.users === 0) return;
    if (logs.result === APIRequestResult.SUCCEEDED) {
        for (const log of logs.payload.logs) e.known.set(log.uuid, log);
        while (e.known.size > keep) e.known.delete(e.known.keys().next().value!);
        const all = Array.from(e.known.values());
        const names = metrics.result === APIRequestResult.SUCCEEDED ? (metrics.payload ?? []).map(m => m.object) : e.progress.metrics;
        e.progress = { logs: all, metrics: names, status: logs.payload.status, phase: phaseOf(all, names, logs.payload.status) };
        e.subs.forEach(notify => notify());
    }
    // Once started (or gone), the session needs no more polling
    if (logs.result === APIRequestResult.SUCCEEDED && logs.payload.status === SessionStatus.STARTING) {
        e.timer = setTimeout(() => poll(uuid), 2000);
    }
}

/** useBuildProgress follows the log of a building session, and how far its build went */
export function useBuildProgress(uuid: string | undefined, active: boolean): IProgress {
    useEffect(() => {
        if (!uuid || !active) return;
        const e = entry(uuid);
        e.users++;
        if (e.users === 1) poll(uuid);
        return () => {
            e.users--;
            if (e.users === 0) {
                clearTimeout(e.timer);
                if (e.subs.size === 0) entries.delete(uuid);
            }
        };
    }, [uuid, active]);
    const subscribe = useCallback((notify: () => void) => {
        if (!uuid) return () => {};
        const e = entry(uuid);
        e.subs.add(notify);
        return () => {
            e.subs.delete(notify);
            if (e.subs.size === 0 && e.users === 0) entries.delete(uuid);
        };
    }, [uuid]);
    return useSyncExternalStore(subscribe, () => (uuid ? entries.get(uuid)?.progress : undefined) ?? initial);
}
