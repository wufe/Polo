import React from 'react';
import { ISession, ITiltDashboard } from '@polo/common/state/types';
import { managerConfiguration } from '@polo/common/utils/configuration';

type TProps = {
    session: ISession;
    dashboards: ITiltDashboard[];
};

export const TiltSessionIntegrationStatusDashboardLink = (props: TProps) => {
    return <div className={'flex'}>
        {props.dashboards.map((dashboard, i) => {
            return <a
                key={dashboard.id}
                href={`${managerConfiguration().integrationsPublicURL}/tilt/${props.session.uuid}/${dashboard.id}`}
                target="_blank"
                className="text-xs uppercase px-3 py-2 rounded-md bg-nord14 text-nord5 hover:text-nord0-lighter hover:bg-nord14-alpha50 active:bg-nord14-darker active:text-nord5 transition-colors duration-200 ease-in-out mx-1">
                Tilt Dashboard {props.dashboards.length > 1 ? i + 1 : ''}
            </a>
        })}
    </div>;
};
