import { create } from 'zustand';

export enum NotificationType {
    INFO    = 'info',
    SUCCESS = 'success',
    WARN    = 'warn',
    ERROR   = 'error',
}

export interface INotification {
    uuid      : string;
    text      : string;
    title     : string;
    type      : NotificationType;
    expiration: number;
    onClick?  : (notification: INotification) => void;
}

export type TNotificationProps = {
    text       : string;
    type?      : NotificationType;
    title?     : string;
    /** Seconds before it disappears; 0 keeps it */
    expiration?: number;
    onClick?   : (notification: INotification) => void;
};

interface IUIState {
    notifications: INotification[];
    addNotification: (props: TNotificationProps) => { notification: INotification; remove: () => void };
    removeNotification: (uuid: string) => void;
}

let notificationCounter = 0;

/** What only the browser knows: the notifications */
export const useUIStore = create<IUIState>((set, get) => ({
    notifications: [],
    addNotification: ({ text, type = NotificationType.INFO, title = '', expiration = 10, onClick }) => {
        const notification: INotification = {
            uuid: `notification-${Date.now()}-${notificationCounter++}`,
            text, type, title, expiration, onClick,
        };
        set({ notifications: [...get().notifications, notification] });
        const remove = () => get().removeNotification(notification.uuid);
        if (expiration > 0) setTimeout(remove, expiration * 1000);
        return { notification, remove };
    },
    removeNotification: uuid => set({ notifications: get().notifications.filter(n => n.uuid !== uuid) }),
}));
