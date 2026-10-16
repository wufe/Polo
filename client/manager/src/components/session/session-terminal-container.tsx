import { useSessionLost } from '@/components/session/session-retrieval-hook';
import { useSessionTerminal } from '@/components/session/session-terminal-hook';
import { useSessionStatus } from '@polo/common/state/queries';
import { ISession, SessionStatus } from '@polo/common/state/types';
import React, { useEffect } from 'react';
import '@xterm/xterm/css/xterm.css';

type TProps = {
	session: ISession;
	onStatus?: (status: SessionStatus) => void;
	onSessionFail?: () => void;
	/** The session already failed: show its output, do not follow its status */
	failed?: boolean;
};

export const SessionTerminalContainer = (props: TProps) => {
	const containerRef = React.useRef<HTMLDivElement>(null);
	useSessionTerminal(props.session.uuid, containerRef);

	const { data, isError } = useSessionStatus(props.session.uuid, 1000, !props.failed);
	const onSessionLost = useSessionLost(props.session.uuid, props.onSessionFail);

	useEffect(() => {
		if (data?.status) props.onStatus?.(data.status);
	}, [data?.status]);

	useEffect(() => {
		if (isError) onSessionLost();
	}, [isError]);

	return <div
		ref={containerRef}
		className={`w-full lg:m-2 lg:mt-5 flex-grow mt-10 mb-10 lg:mb-36 min-w-0 flex-1`}
		id={`terminal`}>

	</div>;
};
