import { QueryClient, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
    createNewSessionAPI, fetchApplicationAPI, markFailedSessionAsAcknowledgedAPI, retrieveFailedSessionAPI,
    retrieveFailedSessionLogsAPI, retrieveGraphAPI, retrieveStatusDataAPI,
} from '../api/applications';
import { APIPayload, APIRequestFailReason, APIRequestResult, unwrap } from '../api/common';
import {
    killSessionAPI, retrieveLogsAndStatusAPI, retrieveSessionAPI, retrieveSessionIntegrationsStatusAPI,
    retrieveSessionStatusAPI, trackSessionAPI, untrackSessionAPI, confirmSessionAPI } from '../api/session';
import { IApplication, ISession, ISessionLog, IStatusData, SessionStatus } from './types';

export const queryClient = new QueryClient({
    defaultOptions: {
        queries: {
            retry: false,
            refetchOnWindowFocus: true,
        },
    },
});

export const keys = {
    status        : ['status'] as const,
    session       : (uuid: string) => ['session', uuid] as const,
    sessionStatus : (uuid: string) => ['session', uuid, 'status'] as const,
    integrations  : (uuid: string) => ['session', uuid, 'integrations'] as const,
    failed        : (uuid: string) => ['failed', uuid] as const,
    failedLogs    : (uuid: string) => ['failed', uuid, 'logs'] as const,
    graph         : (application: string) => ['graph', application] as const,
};

// The event stream drives refreshes; polling is only the fallback when it is down
const fallbackInterval = 10_000;

export type TFailuresByApplication = {
    [applicationName: string]: { acknowledged: ISession[]; unacknowledged: ISession[] };
};

export interface IStatusView extends IStatusData {
    applicationsByName      : Record<string, IApplication>;
    sessionsByApplicationName: Record<string, ISession[]>;
    failuresByApplicationName: TFailuresByApplication;
}

function toView(data: IStatusData): IStatusView {
    const sessions = data.sessions.map(session => ({
        ...session,
        beingReplacedBy: data.sessions.find(s => s.replacesSessions?.includes(session.uuid)),
    }));
    const applicationsByName: Record<string, IApplication> = {};
    for (const application of data.applications) {
        applicationsByName[application.configuration.name] = application;
    }
    const sessionsByApplicationName: Record<string, ISession[]> = {};
    for (const session of sessions) {
        (sessionsByApplicationName[session.applicationName] ??= []).push(session);
    }
    const failuresByApplicationName: TFailuresByApplication = {};
    const failuresOf = (name: string) =>
        (failuresByApplicationName[name] ??= { acknowledged: [], unacknowledged: [] });
    for (const session of data.failures.acknowledged) failuresOf(session.applicationName).acknowledged.push(session);
    for (const session of data.failures.unacknowledged) failuresOf(session.applicationName).unacknowledged.push(session);
    return { ...data, sessions, applicationsByName, sessionsByApplicationName, failuresByApplicationName };
}

/** The status of Polo: applications, alive sessions and failures */
export function useStatus() {
    return useQuery({
        queryKey: keys.status,
        queryFn: () => unwrap(retrieveStatusDataAPI()),
        select: toView,
        refetchInterval: fallbackInterval,
    });
}

/** useSession loads a session once (every interval ms, if given); the event stream refreshes it when it changes */
export function useSession(uuid: string, interval: number | false = false) {
    return useQuery({
        queryKey: keys.session(uuid),
        queryFn: () => unwrap(retrieveSessionAPI(uuid)),
        enabled: !!uuid,
        refetchOnWindowFocus: false,
        refetchInterval: query => query.state.status === 'error' ? false : interval,
    });
}

/** useSessionStatus polls the status of an alive session, and stops once it is gone */
export function useSessionStatus(uuid: string, interval = 1000, enabled = true) {
    return useQuery({
        queryKey: keys.sessionStatus(uuid),
        queryFn: () => unwrap(retrieveSessionStatusAPI(uuid)),
        refetchInterval: query => query.state.status === 'error' ? false : interval,
        enabled,
    });
}

/** useGraph loads the recent history of an application; the event stream refreshes it after each fetch */
export function useGraph(applicationName: string | undefined) {
    return useQuery({
        queryKey: keys.graph(applicationName ?? ''),
        queryFn: () => unwrap(retrieveGraphAPI(applicationName!)),
        enabled: !!applicationName,
        refetchInterval: 60_000,
    });
}

/** useFetchApplication asks Polo to fetch the remote now */
export function useFetchApplication() {
    return useMutation({
        mutationFn: (applicationName: string) => unwrap(fetchApplicationAPI(applicationName)),
    });
}

export function useSessionIntegrations(uuid: string, enabled = true) {
    return useQuery({
        queryKey: keys.integrations(uuid),
        queryFn: () => unwrap(retrieveSessionIntegrationsStatusAPI(uuid)),
        refetchInterval: query => query.state.status === 'error' ? false : 2000,
        enabled,
    });
}

export function useFailedSession(uuid: string, enabled = true) {
    return useQuery({
        queryKey: keys.failed(uuid),
        queryFn: () => unwrap(retrieveFailedSessionAPI(uuid)),
        enabled,
    });
}

export function useFailedSessionLogs(uuid: string, enabled = true) {
    return useQuery({
        queryKey: keys.failedLogs(uuid),
        queryFn: () => unwrap(retrieveFailedSessionLogsAPI(uuid)),
        enabled,
    });
}

/**
 * useSessionLogs polls the logs of an alive session every second, asking only for the
 * ones after the last it got (the server sends them all again when that one is gone),
 * and keeps them in order by UUID. failed is set once the session is not alive anymore,
 * unauthorized when they may not be read (a visitor, once the session started).
 * With untilStarted the polling ends once the session started.
 */
export function useSessionLogs(uuid: string, enabled = true, untilStarted = false) {
    const [logs, setLogs] = useState<ISessionLog[]>([]);
    const [status, setStatus] = useState<SessionStatus | null>(null);
    const [failed, setFailed] = useState(false);
    const [unauthorized, setUnauthorized] = useState(false);
    const known = useRef(new Map<string, ISessionLog>());
    // Read at each poll: it may become known while polling
    const stopOnceStarted = useRef(untilStarted);
    stopOnceStarted.current = untilStarted;

    useEffect(() => {
        if (!enabled) return;
        let cancelled = false;
        let timeout: ReturnType<typeof setTimeout> | undefined;
        known.current = new Map();
        setLogs([]);
        setFailed(false);
        let last: string | undefined;

        const poll = async () => {
            const response = await retrieveLogsAndStatusAPI(uuid, last);
            if (cancelled) return;
            if (response.result !== APIRequestResult.SUCCEEDED) {
                if (response.reason === APIRequestFailReason.UNAUTHORIZED) setUnauthorized(true);
                else setFailed(true);
                return;
            }
            let changed = false;
            for (const log of response.payload.logs) {
                if (!known.current.has(log.uuid)) {
                    known.current.set(log.uuid, log);
                    last = log.uuid;
                    changed = true;
                }
            }
            if (changed) setLogs(Array.from(known.current.values()));
            setStatus(response.payload.status);
            if (stopOnceStarted.current && response.payload.status === SessionStatus.STARTED) return;
            timeout = setTimeout(poll, 1000);
        };
        poll();
        return () => {
            cancelled = true;
            clearTimeout(timeout);
        };
    }, [uuid, enabled]);

    return { logs, status, failed, unauthorized };
}

function invalidating<T>(client: QueryClient, run: () => Promise<APIPayload<T>>) {
    return async () => {
        const result = await run();
        client.invalidateQueries({ queryKey: keys.status });
        return result;
    };
}

export function useSessionActions() {
    const client = useQueryClient();
    return useMemo(() => ({
        create: (applicationName: string, checkout: string) =>
            invalidating(client, () => createNewSessionAPI(applicationName, checkout))(),
        kill: (uuid: string) => invalidating(client, () => killSessionAPI(uuid))(),
        confirm: (uuid: string) => invalidating(client, () => confirmSessionAPI(uuid))(),
        track: (uuid: string) => trackSessionAPI(uuid),
        untrack: () => untrackSessionAPI(),
        acknowledgeFailure: (uuid: string) =>
            invalidating(client, () => markFailedSessionAsAcknowledgedAPI(uuid))(),
        /** Acknowledges several failures, then reads the status once: it resolves when the page has it */
        acknowledgeFailures: async (uuids: string[]) => {
            const results = await Promise.all(uuids.map(uuid => markFailedSessionAsAcknowledgedAPI(uuid)));
            await client.invalidateQueries({ queryKey: keys.status });
            return results;
        },
    }), [client]);
}

export function useAcknowledgeFailure() {
    const client = useQueryClient();
    return useMutation({
        mutationFn: (uuid: string) => unwrap(markFailedSessionAsAcknowledgedAPI(uuid)),
        onSettled: () => client.invalidateQueries({ queryKey: keys.status }),
    });
}
