import { useEffect, useRef } from "react";
import { IApplication, IApplicationNotification } from "@polo/common/state/types";
import { useNotification } from "@polo/common/state/notifications/notification-hook";
import { NotificationType } from "@polo/common/state/ui-store";

export enum ApplicationNotificationLevel {
    CRITICAL = 'critical'
}

type TShownNotification = {
    appNotification: IApplicationNotification;
    remove: () => void;
};

/**
 * useApplicationNotifications shows the notifications of the application (git errors, for example):
 * one per type, removed once the server drops them
 */
export const useApplicationNotifications = (application: IApplication) => {

    const { notify } = useNotification();
    const shown = useRef<Record<string, TShownNotification>>({});
    const notifications = application.notifications ?? [];
    // The notifications only change when their UUIDs do
    const signature = notifications.map(n => n.uuid).join(',');

    useEffect(() => {
        const byType: Record<string, IApplicationNotification> = {};
        const byUUID: Record<string, IApplicationNotification> = {};
        for (const notification of notifications) {
            byType[notification.type] ??= notification;
            byUUID[notification.uuid] ??= notification;
        }

        for (const [uuid, { remove }] of Object.entries(shown.current)) {
            if (!byUUID[uuid]) {
                remove();
                delete shown.current[uuid];
            }
        }
        for (const notification of Object.values(byType)) {
            if (shown.current[notification.uuid]) continue;
            const type = notification.level === ApplicationNotificationLevel.CRITICAL ?
                NotificationType.ERROR :
                NotificationType.INFO;
            const { remove } = notify({
                text: notification.description,
                type,
                expiration: notification.permanent ? 0 : 10,
            });
            shown.current[notification.uuid] = { appNotification: notification, remove };
        }
    }, [signature]);

    // Leaving the application removes what it showed
    useEffect(() => () => {
        for (const { remove } of Object.values(shown.current)) remove();
        shown.current = {};
    }, [application.configuration.name]);
}
