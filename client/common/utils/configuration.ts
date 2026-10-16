import { IManagerConfiguration } from '../state/types';

declare global {
    interface Window {
        /** Written by Polo into manager.html (an empty object in development) */
        configuration?: Partial<IManagerConfiguration>;
    }
}

export const managerConfiguration = (): Partial<IManagerConfiguration> => window.configuration ?? {};
