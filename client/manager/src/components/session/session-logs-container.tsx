import { SessionLogs } from '@/components/session/session-logs';
import { useSessionLost } from '@/components/session/session-retrieval-hook';
import { useSessionLogs } from '@polo/common/state/queries';
import { ISession, SessionStatus } from '@polo/common/state/types';
import React, { useEffect } from 'react';

type TProps = {
	session: ISession;
	onStatus: (status: SessionStatus) => void;
	setOverlayBottom: (val: number) => void;
	onSessionFail: () => void;
}

export const SessionLogsContainer = (props: TProps) => {
	const { logs, status, failed } = useSessionLogs(props.session.uuid);
	const onSessionLost = useSessionLost(props.session.uuid, props.onSessionFail);

	useEffect(() => {
		if (status) props.onStatus(status);
	}, [status]);

	useEffect(() => {
		if (failed) onSessionLost();
	}, [failed]);

	const setOverlayProportions = (proportions: number) => {
		const percentage = parseInt(`${proportions * 100}`);
		const inversePercentage = 100 - percentage;
		props.setOverlayBottom(inversePercentage);
	};

	return <SessionLogs
		logs={logs}
		onLogsProportionChanged={setOverlayProportions} />;
};
