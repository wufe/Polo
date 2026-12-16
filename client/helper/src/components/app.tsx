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
import { readActivityMode, THelperActivityMode } from './session/use-activity';

type TProps = {
    session: IAPISession | null;
    placement: TPlacement;
    /** Its Logs leads to the build page: for who may watch the session */
    logs: boolean;
    /** What it shows of the session replacing this one (helper.activity) */
    activity: THelperActivityMode;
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
        <HelperSession session={props.session} placement={props.placement} logs={props.logs} activityMode={props.activity} />
    </HelperStatusProvider>
};

/**
 * readSession reads the session Polo put into the page: base64 JSON, in a data block (a script
 * of type application/json, which no script policy of the page blocks: nothing runs it)
 */
const readSession = (): IAPISession | null => {
    try {
        const encoded = JSON.parse(document.getElementById('polo-session-data')?.textContent ?? 'null');
        if (typeof encoded !== 'string') return null;
        const bytes = Uint8Array.from(atob(encoded), c => c.charCodeAt(0));
        return JSON.parse(new TextDecoder().decode(bytes));
    } catch {
        return null;
    }
};

// Read once: pages that rebuild their body may remove the data block with the helper
const session = readSession();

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
    root.render(<App session={session} placement={placement} logs={host.getAttribute('data-logs') !== 'false'}
        activity={readActivityMode(host.getAttribute('data-activity'))} />);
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
        helper.setAttribute('data-logs', mountedOn?.getAttribute('data-logs') ?? 'true');
        helper.setAttribute('data-activity', mountedOn?.getAttribute('data-activity') ?? 'off');
        document.body.prepend(helper);

        mountedOn = helper;
        root = mount(helper);
    }
}, 1000);
