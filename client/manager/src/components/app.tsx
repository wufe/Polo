import React from 'react';
import { BrowserRouter, Route, Routes } from 'react-router-dom';
import '@/tailwind.css';
import './app.scss';
import { useEventStream } from '@polo/common/state/events';

const Home = React.lazy(() => import('@/components/home/home-page'));
const Build = React.lazy(() => import('@/components/build/build-page'));
const Failure = React.lazy(() => import('@/components/build/build-page').then(m => ({ default: m.FailurePage })));

export const App = () => {
    // Server-Sent Events refresh the status and the sessions as they change
    useEventStream();

    return <BrowserRouter>
        <React.Suspense fallback="">
            <Routes>
                <Route path="/_polo_/" element={<Home />} />
                <Route path="/_polo_/session/failing/:uuid" element={<Failure />} />
                <Route path="/_polo_/session/:uuid/*" element={<Build />} />
            </Routes>
        </React.Suspense>
    </BrowserRouter>;
};
