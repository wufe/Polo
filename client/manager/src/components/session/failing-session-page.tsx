import React from 'react';
import { useParams } from 'react-router-dom';
import FailingSession from './failing-session';

export const FailingSessionPage = () => {
    const { uuid = '' } = useParams();
    return <FailingSession uuid={uuid} />
};

export default FailingSessionPage;
