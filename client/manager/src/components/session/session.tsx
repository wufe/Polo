import { SessionLogsContainer } from '@/components/session/session-logs-container';
import { useNotification } from '@polo/common/state/notifications/notification-hook';
import { ISession, SessionStatus } from '@polo/common/state/types';
import { useSessionIntegrations } from '@polo/common/state/queries';
import { buildFailedNotification } from '@polo/common/state/notifications/build-failed-notification';
import { managerConfiguration } from '@polo/common/utils/configuration';
import React, { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { CommitMessage } from '../shared/commit-message';
import '@polo/manager/src/components/session/session.scss';
import { SessionIntegrationsStatus } from './integrations-status/session-integrations-status';

// xterm is only loaded with advanced_terminal_output
const SessionTerminalContainer = React.lazy(() =>
    import('./session-terminal-container').then(m => ({ default: m.SessionTerminalContainer })));

const useAdvancedTerminal = !!managerConfiguration().advancedTerminalOutput;

type TProps = {
    session: ISession;
    onStatus: (status: SessionStatus) => void;
};

export const Session = (props: TProps) => {
    const navigate = useNavigate();
    const { notify, dismiss } = useNotification();
    const [overlayBottom, setOverlayBottom] = useState(100);
    // The terminal view polls the integrations; the logs view shows the ones loaded with the session
    const { data: integrations } = useSessionIntegrations(props.session.uuid, useAdvancedTerminal);

    const onSessionFail = () => {
        notify(
            buildFailedNotification(
                props.session,
                notification =>
                    dismiss(notification.uuid)
            )
        );
        navigate(`/_polo_/session/failing/${props.session.uuid}`, { replace: true });
    };

    return <div className="
        mx-auto w-full max-w-6xl flex flex-col min-w-0 min-h-0 flex-1 pt-3 font-quicksand" style={{ maxHeight: 'calc(100vh - 120px)' }}>
        <div className="main-gradient-faded absolute left-0 right-0 top-0 pointer-events-none" style={{ bottom: `${overlayBottom}%`, zIndex: 1 }}></div>
        <h1 className="text-4xl px-2 lg:px-0 mb-3 font-quicksand font-light text-nord1 dark:text-nord5 z-10">
            Session
        </h1>
        <div className="text-lg text-nord1 dark:text-nord5 mb-4 z-10 border-l pl-3 border-gray-500 flex justify-between min-w-full">
            <span>{props.session.displayName}</span>
            <div>
                <SessionIntegrationsStatus
                    session={props.session}
                    integrationsStatus={integrations ?? props.session.integrations} />
            </div>
        </div>
        <CommitMessage {...props.session} maxHeight />
        {useAdvancedTerminal && <React.Suspense fallback=""><SessionTerminalContainer session={props.session} onStatus={props.onStatus} onSessionFail={onSessionFail} /></React.Suspense>}
        {!useAdvancedTerminal && <SessionLogsContainer session={props.session} onStatus={props.onStatus} setOverlayBottom={setOverlayBottom} onSessionFail={onSessionFail} />}

    </div>
};

export default Session;
