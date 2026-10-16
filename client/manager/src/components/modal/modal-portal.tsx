import { useUIStore } from '@polo/common/state/ui-store';
import React, { useEffect, useLayoutEffect } from 'react';
import { createPortal } from 'react-dom';
import { useModal } from './modal-hooks';
import './modal.scss';

export const ModalContainer = (props: React.PropsWithChildren<{}>) => {

    const { hide } = useModal();

    useLayoutEffect(() => {
        const listener = (e: KeyboardEvent) => {
            if (e.key === 'Escape') hide();
        };
        document.addEventListener('keydown', listener);
        return () => document.removeEventListener('keydown', listener);
    }, [hide]);

    return <div className="modal" onClick={hide}>
        <div className="__content" onClick={e => e.stopPropagation()}>
            {props.children}
        </div>
    </div>;
}

export const ModalPortal = (props: React.PropsWithChildren<{ name: string }>) => {
    const visible = useUIStore(state => state.modal.visible && state.modal.name === props.name);
    const target = document.getElementById('modal');
    if (!visible || !target) return null;
    return createPortal(<ModalContainer>{props.children}</ModalContainer>, target);
}

export const Modal = (props: React.PropsWithChildren<{ name: string }>) => {
    const { hide } = useModal();
    const visible = useUIStore(state => state.modal.visible && state.modal.name === props.name);

    // Closing the page closes its modal (and only its own)
    useEffect(() => () => {
        if (useUIStore.getState().modal.name === props.name) hide();
    }, [props.name, hide]);

    return visible ? <ModalPortal name={props.name}>{props.children}</ModalPortal> : null;
}
