import React, { MouseEventHandler } from 'react';
import './notification.scss';
import classnames from 'classnames';
import { XIcon } from '@heroicons/react/outline'
import { INotification, NotificationType, useUIStore } from '@polo/common/state/ui-store';

type TProps = {
    notification: INotification;
};
export const Notification = ({ notification }: React.PropsWithChildren<TProps>) => {
    const { expiration, text, type } = notification;
    const removeNotification = useUIStore(state => state.removeNotification);
    let title = notification.title;

    if (!title) {
        switch (type) {
            case NotificationType.ERROR:
                title = 'Error';
                break;
            case NotificationType.WARN:
                title = 'Warning';
                break;
            case NotificationType.INFO:
                title = 'Info';
                break;
            case NotificationType.SUCCESS:
                title = 'Success';
                break;
        }
    }

    const onCloseClick: MouseEventHandler<HTMLDivElement> = event => {
        event.stopPropagation();
        removeNotification(notification.uuid);
    }

    return <div className={classnames('notification', {
        '--success': type === NotificationType.SUCCESS,
        '--danger' : type === NotificationType.ERROR,
        '--info'   : type === NotificationType.INFO || type === NotificationType.WARN,
    })} onClick={() => notification.onClick?.(notification)}>
        <div className="__title">{title}</div>
        <div style={{ display: 'flex', flexDirection: 'column' }}>
            {text.split('\n').map((line, index) => <span key={index}>
                {line}
                <br />
            </span>)}
        </div>
        <div className="__loading-bar" style={{
            animationDuration: `${expiration}s`
        }}></div>
        <div className="__icon-wrapper" onClick={onCloseClick}>
            <XIcon className="w-4 h-4" />
        </div>
    </div>
}
