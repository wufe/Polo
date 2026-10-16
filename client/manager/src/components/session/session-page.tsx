import { APIError } from '@polo/common/api/common';
import { SessionStatus } from '@polo/common/state/types';
import { useSession, useSessionActions } from '@polo/common/state/queries';
import React, { useEffect, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { Session } from './session';

export const SessionPage = () => {

    const params = useParams();
    const uuid = params.uuid ?? '';
    const catchall = params['*'] ?? '';
    const [loading, setLoading] = useState(false);
    // The live status, from the logs or the terminal of the session
    const [liveStatus, setLiveStatus] = useState<SessionStatus | null>(null);

    const navigate = useNavigate();
    const { track } = useSessionActions();
    const { data: session, error } = useSession(uuid);

    useEffect(() => {
        setLiveStatus(null);
        setLoading(false);
    }, [uuid]);

    useEffect(() => {
        // Only when it could not be loaded at all: once dead, the logs take it to the failure page
        if (error && !session) {
            alert(error instanceof APIError ? error.reason : String(error));
            navigate(`/_polo_/`);
        }
    }, [error, session]);

    const status = liveStatus ?? session?.status;

    useEffect(() => {
        const onLogsPage = catchall.startsWith('logs');
        if (session && !onLogsPage && status === SessionStatus.STARTED) {
            setLoading(true);
            track(session.uuid)
                .then(request => {
                    if (request.result === 'succeeded') {
                        location.href = `/${catchall}${location.search}`;
                    }
                });
        }
    }, [session?.uuid, status]);

    if (!session || session.uuid !== uuid || loading) return null;

    return <Session session={session} onStatus={setLiveStatus} />
};

export default SessionPage;
