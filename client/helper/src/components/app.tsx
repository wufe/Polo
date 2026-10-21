import { IAPISession } from '@polo/common/api/session';
import React from 'react';
import { createRoot, Root } from 'react-dom/client';
import styles from './helper.css?inline';
import reviewStyles from './review/review.css?inline';
import { HelperSession } from './session/helper-session';
import { HelperStatusContext } from './contexts';
import { HelperOverlay } from './overlay/helper-overlay';
import { HelperStatusProvider } from './status/helper-status-provider';
import { loadPlacement, placeHost, TPlacement } from './placement';

type TProps = {
    session: IAPISession;
    placement: TPlacement;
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
        <HelperSession session={props.session} placement={props.placement} />
    </HelperStatusProvider>
};

// The helper lives in a shadow root: the page's CSS cannot break it, and its own CSS
// cannot leak into the page (F5)
const mount = (host: HTMLElement) => {
    // Where it was dropped last on this site, or the configured corner (helper.position)
    const placement = loadPlacement({
        x: host.getAttribute('data-pos-x') === 'right' ? 'right' : 'left',
        y: host.getAttribute('data-pos-y') === 'top' ? 'top' : 'bottom',
    });
    Object.assign(host.style, { position: 'fixed', zIndex: '2147483000' });
    placeHost(host, placement);
    const shadow = host.shadowRoot ?? host.attachShadow({ mode: 'open' });
    shadow.replaceChildren();
    const style = document.createElement('style');
    style.textContent = styles + reviewStyles;
    const container = document.createElement('div');
    shadow.append(style, container);
    const root = createRoot(container);
    root.render(<App session={window.currentSession} placement={placement} />);
    return root;
};

let mountedOn = document.getElementById('polo-session-helper');
let root: Root | null = mountedOn ? mount(mountedOn) : null;

// Pages that rebuild their body remove the helper: put it back
setInterval(() =>
{
    if (!document.getElementById('polo-session-helper'))
    {
        // The previous instance, detached from the page, would keep polling the session status
        root?.unmount();

        const helper = document.createElement('div');
        helper.id = 'polo-session-helper';
        helper.setAttribute('data-pos-x', mountedOn?.getAttribute('data-pos-x') ?? 'left');
        helper.setAttribute('data-pos-y', mountedOn?.getAttribute('data-pos-y') ?? 'bottom');
        document.body.prepend(helper);

        mountedOn = helper;
        root = mount(helper);
    }
}, 1000);


declare global {
    interface Window {
        currentSession: IAPISession;
    }
}
