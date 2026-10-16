import React from 'react';
import { createPortal } from 'react-dom';
import { NotificationsContainer } from './notifications-container';
import { useUIStore } from '@polo/common/state/ui-store';

export const NotificationsPortal = () => {
    const notifications = useUIStore(state => state.notifications);
    const target = document.getElementById('notifications');
    if (!target) return null;
    return createPortal(<NotificationsContainer notifications={notifications} />, target);
};
