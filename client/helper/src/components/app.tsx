import { IAPISession } from '@polo/common/api/session';
import React, {  } from 'react';
import './app.scss';
import { HelperSession } from './session/helper-session';
import { render, unmountComponentAtNode } from 'react-dom';
import { HelperStatusContext } from './contexts';
import { HelperOverlay } from './overlay/helper-overlay';
import { HelperStatusProvider } from './status/helper-status-provider';

type TProps = {
    session: IAPISession;
}
export const App = (props: TProps) => {

    if (!props.session)
        return null;

    const { age, status, killReason, replacedBy } = props.session;

    return <HelperStatusProvider
        uuid={props.session.uuid}
        initial={{
            age,
            status,
            killReason,
            replacedBy
        }}>
        <HelperStatusContext.Consumer>
            {({ helperStatus }) => <HelperOverlay helperStatus={helperStatus} />}
        </HelperStatusContext.Consumer>
        <div className="session-helper__component">
            <HelperSession session={props.session} />
        </div>
    </HelperStatusProvider>
};

let mountedOn = document.getElementById('polo-session-helper');
render(<App session={window.currentSession} />, mountedOn);

// Pages that rebuild their body remove the helper: put it back
setInterval(() =>
{
    if (!document.getElementById('polo-session-helper'))
    {
        // The previous instance, detached from the page, kept polling the session status
        if (mountedOn)
            unmountComponentAtNode(mountedOn);

        const helper = document.createElement('div');
        helper.id = 'polo-session-helper';
        helper.setAttribute('data-pos-x', 'left');
        helper.setAttribute('data-pos-y', 'bottom');
        document.body.prepend(helper);

        mountedOn = helper;
        render(<App session={window.currentSession} />, helper);
    }
}, 1000);


declare global {
    interface Window {
        currentSession: any;
    }
}