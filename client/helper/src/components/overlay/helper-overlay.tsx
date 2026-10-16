import React, { memo, useLayoutEffect } from 'react';
import { HelperStatus } from '../contexts';

const setStyleToSiblings = (setStyle: (style: CSSStyleDeclaration) => void) => {
    const body = document.getElementsByTagName('body')[0];
    if (body) {
        Array.from(body.children)
            .forEach((child: HTMLElement) => {
                if (!child.matches('#polo-session-helper'))
                    setStyle(child.style);
            })
    }
}

const idleStatus = HelperStatus.EXPIRED;

export const HelperOverlay = memo((props: { helperStatus: HelperStatus }) => {

    useLayoutEffect(() => {
        if (props.helperStatus === idleStatus) {
            setStyleToSiblings(style => style.filter = 'blur(5px)');
        } else {
            setStyleToSiblings(style => style.filter = '');
        }
    }, [props.helperStatus]);

    if (props.helperStatus !== idleStatus)
        return null;

    return <div className="overlay" role="alertdialog" aria-label="The session has expired">
        <div className="card">
            <div className="title">The session has expired</div>
            <div className="text">It stopped after a while without visits. Polo can start it again.</div>
            <a href="/_polo_/">Back to Polo</a>
        </div>
    </div>;
}, (prev, next) => prev.helperStatus === next.helperStatus);