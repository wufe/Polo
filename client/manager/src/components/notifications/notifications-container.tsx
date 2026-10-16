import React from 'react';
import { Notification } from './notification';
import { INotification } from '@polo/common/state/ui-store';

type TProps = {
    notifications: INotification[];
};
export const NotificationsContainer = (props: React.PropsWithChildren<TProps>) => {
    return <div className="fixed right-6 left-6 bottom-10 sm:left-auto z-50 text-nord0 dark:text-nord4">
        {props.notifications.map(notification =>
            <Notification
                key={notification.uuid}
                notification={notification} />)}
    </div>;
}
