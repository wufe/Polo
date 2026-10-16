import { IApplication } from '@polo/common/state/types';
import React from 'react';
import { useApplicationNotifications } from './application-notification-hook';

type TProps = {
    application: IApplication;
}
export const ApplicationNotifications = ({ application }: TProps) => {

    useApplicationNotifications(application);

    return <></>;
}
