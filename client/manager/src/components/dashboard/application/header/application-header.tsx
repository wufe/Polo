import { useModal } from '@/components/modal/modal-hooks';
import { ISession } from '@polo/common/state/types';
import { TFailuresByApplication } from '@polo/common/state/queries';
import React from 'react';
import { ApplicationOptionsModal } from '../options/application-options-modal';
import './application-header.scss';
import { useNavigate } from 'react-router-dom';
import { Button } from '@polo/common/components/elements/button/button';
import { MenuIcon } from '@polo/common/components/elements/icons/menu/menu-icon';

type TProps = {
    name: string;
    filename: string;

    showApplicationSelector?: boolean;
    onApplicationsSelectorClick?: () => void;

    failures: TFailuresByApplication[string] | undefined;
}
export const ApplicationHeader = (props: TProps) => {
    const { show, hide } = useModal();
    const navigate = useNavigate();

    const anyUnacknowledged = props.failures && props.failures.unacknowledged.length > 0;

    const applicationOptionsModalName = `application-options-${props.name}`;

    const goTo = (session: ISession) => {
        hide();
        navigate(`/_polo_/session/failing/${session.uuid}`);
    }

    const onApplicationHeaderClick = () => {
        if (props.showApplicationSelector) {
            props.onApplicationsSelectorClick?.();
        }
    };

    const onApplicationOptionsClick = (event: React.MouseEvent) => {
        event.stopPropagation();
        show(applicationOptionsModalName);
    };

    return <div className="application-header">
        <div className="flex justify-between min-w-0 max-w-full flex-nowrap">
            <div className="flex-grow flex-shrink pr-6 min-w-0" onClick={onApplicationHeaderClick}>
                <h3 className="text-xl lg:text-2xl leading-10 font-bold overflow-hidden overflow-ellipsis whitespace-nowrap __title" title={props.name}>{props.name}</h3>
                <span className="text-gray-400 text-sm __filename">{props.filename}</span>
            </div>
            <Button
                ghost
                largeIcon
                onClick={onApplicationOptionsClick}
                icon={<MenuIcon />}>
                {anyUnacknowledged && <div className="__error-circle"></div>}
            </Button>
        </div>


        <ApplicationOptionsModal
            modalName={applicationOptionsModalName}
            applicationName={props.name}
            failures={props.failures}
            onSessionClick={goTo} />
    </div>
};

