import { ISession } from "../types";
import { NotificationType, TNotificationProps } from "../ui-store";

export const buildFailedNotification = (session: ISession, onClick: TNotificationProps['onClick']): TNotificationProps => ({
    text: 'Build failed',
    type: NotificationType.ERROR,
    onClick
});
