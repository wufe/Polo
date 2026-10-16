import React from 'react';
import { BrowserRouter, Route, Routes } from 'react-router-dom';
import '@/tailwind.css';
import './app.scss';
import whiteLogo from '@/assets/white-logo.png';
import blackLogo from '@/assets/black-logo.png';
import { useEventStream } from '@polo/common/state/events';
import { useUIStore } from '@polo/common/state/ui-store';
import { useMe } from '@polo/common/state/me';
import { Notifications } from './notifications/notifications';

const Dashboard = React.lazy(() => import('@/components/dashboard/dashboard-page'));
const Session = React.lazy(() => import('@/components/session/session-page'));
const FailingSessionPage = React.lazy(() => import('@/components/session/failing-session-page'));

export const App = () => {
    // Server-Sent Events refresh the status and the sessions as they change
    useEventStream();
    const modalVisible = useUIStore(state => state.modal.visible);
    // Who is signed in, when Polo asks for a sign-in (404 otherwise: nothing shown)
    const { data: me } = useMe();

    return <>
            <div className={`
            flex-1
            w-full
            flex
            flex-col
            items-stretch
            justify-stretch
            min-w-0
            min-h-0
            relative
            text-black
            bg-gradient-to-br
            from-gray-50
            to-gray-100
            dark:from-nord-4 dark:to-nord-1
            dark:bg-gray-800
            dark:text-gray-300
            manager-app
            ${modalVisible ? '--blurred' : ''}
            `}>
            <div className="flex pt-10 pb-8 z-10">
                <div className="w-full mx-auto lg:max-w-1500 lg:px-20 text-center lg:text-left">
                    <a href="/_polo_/">
                        <picture>
                            <source srcSet={whiteLogo} media="(prefers-color-scheme: dark)" />
                            <img src={blackLogo} width="200" className="cursor-pointer inline-block" />
                        </picture>
                    </a>
                </div>
            </div>
            <BrowserRouter>
                <React.Suspense fallback="">
                    <Routes>
                        <Route path="/_polo_/" element={<Dashboard />} />
                        <Route path="/_polo_/session/failing/:uuid" element={<FailingSessionPage />} />
                        <Route path="/_polo_/session/:uuid/*" element={<Session />} />
                    </Routes>
                </React.Suspense>
            </BrowserRouter>
            {me && <div className="absolute right-5 top-5 z-10 text-xs flex items-center gap-3 text-gray-500 dark:text-gray-400">
                <span title={me.role}>{me.name}{me.role === 'viewer' ? ' (viewer)' : ''}</span>
                <a className="underline" href="/_polo_/auth/logout">Sign out</a>
            </div>}
            <div className="absolute right-5 bottom-5 z-10 uppercase text-xs tracking-widest flex items-center">
                <a className="" target="_blank" href="https://github.com/wufe/polo">
                    Powered by <b>@wufe/polo</b>
                </a>
            </div>
        </div>
        <Notifications />
    </>;
};
