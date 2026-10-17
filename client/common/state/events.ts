import { useQueryClient } from '@tanstack/react-query';
import { useEffect } from 'react';
import { keys } from './queries';

export interface IPoloEvent {
    type        : string;
    kind        : 'application' | 'session';
    application?: string;
    session?    : string;
    checkout?   : string;
    status?     : string;
    at          : string;
}

/**
 * useEventStream refreshes what an event says changed, from GET /_polo_/api/events
 * (Server-Sent Events). The status is refetched at most every 300ms; the browser
 * reconnects by itself when the stream drops.
 */
export function useEventStream(onEvent?: (event: IPoloEvent) => void) {
    const client = useQueryClient();
    useEffect(() => {
        if (typeof EventSource === 'undefined') return;
        const source = new EventSource('/_polo_/api/events');
        let pending: ReturnType<typeof setTimeout> | undefined;
        const refreshStatus = () => {
            if (pending) return;
            pending = setTimeout(() => {
                pending = undefined;
                client.invalidateQueries({ queryKey: keys.status });
            }, 300);
        };
        source.onmessage = message => {
            let event: IPoloEvent;
            try {
                event = JSON.parse(message.data);
            } catch {
                return;
            }
            refreshStatus();
            if (event.kind === 'session' && event.session) {
                client.invalidateQueries({ queryKey: keys.session(event.session) });
            }
            if (event.kind === 'application' && event.type === 'fetch_completed' && event.application) {
                client.invalidateQueries({ queryKey: keys.graph(event.application) });
            }
            onEvent?.(event);
        };
        return () => {
            clearTimeout(pending);
            source.close();
        };
    }, [client, onEvent]);
}
