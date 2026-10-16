import { ISession, ISessionIntegrations } from '@polo/common/state/types';
import React from 'react';
import { TiltSessionIntegrationStatusDashboardLink } from './tilt/tilt-session-integration-status-dashboard-link';

type TProps = {
    session: ISession;
    integrationsStatus: ISessionIntegrations | undefined;
};

export const SessionIntegrationsStatus = (props: TProps) => {
    return <TiltSessionIntegrationStatusDashboardLink
        session={props.session}
        dashboards={props.integrationsStatus?.tilt?.dashboards ?? []} />;
};
