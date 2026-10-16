import { useAcknowledgeFailure, useFailedSession, useFailedSessionLogs } from '@polo/common/state/queries';
import { managerConfiguration } from '@polo/common/utils/configuration';
import React, { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { CommitMessage } from '../shared/commit-message';
import { SessionLogs } from './session-logs';
import '@polo/manager/src/components/session/failing-session.scss';

// xterm is only loaded with advanced_terminal_output
const SessionTerminalContainer = React.lazy(() =>
    import('./session-terminal-container').then(m => ({ default: m.SessionTerminalContainer })));

const useAdvancedTerminal = !!managerConfiguration().advancedTerminalOutput;

type TProps = {
    uuid: string;
}
export const FailingSession = (props: TProps) => {

    const [overlayBottom, setOverlayBottom] = useState(100);
    const navigate = useNavigate();
    const { data: session, isError } = useFailedSession(props.uuid);
    const { data: logs } = useFailedSessionLogs(props.uuid, !useAdvancedTerminal);
    const { mutate: acknowledge } = useAcknowledgeFailure();

    const setOverlayProportions = (proportions: number) => {
        const percentage = parseInt(`${proportions * 100}`);
        const inversePercentage = 100 - percentage;
        setOverlayBottom(inversePercentage);
    }

    // Seeing the failure acknowledges it
    useEffect(() => {
        acknowledge(props.uuid);
    }, [props.uuid]);

    useEffect(() => {
        if (isError) navigate(`/_polo_/`);
    }, [isError]);

    if (!session) return null;

    return <div className="
        mx-auto w-full max-w-6xl flex flex-col min-w-0 min-h-0 flex-1 pt-3 font-quicksand" style={{ maxHeight: 'calc(100vh - 120px)' }}>
        <div className="main-gradient-faded absolute left-0 right-0 top-0 pointer-events-none" style={{ bottom: `${overlayBottom}%`, zIndex: 1 }}></div>
        <h1 className="text-4xl px-2 lg:px-0 mb-3 font-quicksand font-light text-nord1 dark:text-nord5 z-10">
            Failing session
        </h1>
        <div className="text-lg text-nord1 dark:text-nord5 mb-4 z-10 border-l pl-3 border-gray-500">
            <span>{session.displayName}</span>
        </div>
        <CommitMessage {...session} maxHeight />
        {useAdvancedTerminal && <React.Suspense fallback=""><SessionTerminalContainer session={session} failed /></React.Suspense>}
        {!useAdvancedTerminal && <SessionLogs
            failed
            logs={logs ?? []}
            onLogsProportionChanged={setOverlayProportions} />}
    </div>
};

export default FailingSession;
