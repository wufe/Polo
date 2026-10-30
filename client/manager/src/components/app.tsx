import React from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import '@/tailwind.css';
import './app.scss';
import { useEventStream } from '@polo/common/state/events';

const Home = React.lazy(() => import('@/components/home/home-page'));
const Build = React.lazy(() => import('@/components/build/build-page'));
const Failure = React.lazy(() => import('@/components/build/build-page').then(m => ({ default: m.FailurePage })));
const SignIn = React.lazy(() => import('@/components/sign-in/sign-in-page'));
const Admin = React.lazy(() => import('@/components/admin/admin-page'));
const Account = React.lazy(() => import('@/components/admin/account-page'));
const Access = React.lazy(() => import('@/components/admin/access-page'));
const Applications = React.lazy(() => import('@/components/admin/applications/applications-page'));
const Server = React.lazy(() => import('@/components/admin/server-page'));

export const App = () => location.pathname.startsWith('/_polo_/auth/')
    // The sign-in page asks Polo for nothing that needs a sign-in (the event stream does)
    ? <React.Suspense fallback=""><SignIn /></React.Suspense>
    : <Manager />;

const Manager = () => {
    // Server-Sent Events refresh the status and the sessions as they change
    useEventStream();

    return <BrowserRouter>
        <React.Suspense fallback="">
            <Routes>
                <Route path="/_polo_/" element={<Home />} />
                <Route path="/_polo_/admin" element={<Navigate to="/_polo_/admin/users" replace />} />
                <Route path="/_polo_/admin/users" element={<Admin />} />
                <Route path="/_polo_/admin/access/:name?" element={<Access />} />
                <Route path="/_polo_/admin/applications/:name?/:tab?" element={<Applications />} />
                <Route path="/_polo_/admin/server" element={<Server />} />
                <Route path="/_polo_/account" element={<Account />} />
                <Route path="/_polo_/session/failing/:uuid" element={<Failure />} />
                <Route path="/_polo_/session/:uuid/*" element={<Build />} />
            </Routes>
        </React.Suspense>
    </BrowserRouter>;
};
