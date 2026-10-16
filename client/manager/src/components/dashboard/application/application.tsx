import React, { useState } from 'react';
import './application.scss';
import { useNavigate } from 'react-router-dom';
import { APIRequestResult } from '@polo/common/api/common';
import { IApplication, ISession } from '@polo/common/state/types';
import { TFailuresByApplication, useSessionActions } from '@polo/common/state/queries';
import { onSessionFailure } from '@polo/common/state/failures';
import { NotificationType } from '@polo/common/state/ui-store';
import { useNotification } from '@polo/common/state/notifications/notification-hook';
import { buildFailedNotification } from '@polo/common/state/notifications/build-failed-notification';
import { ApplicationCheckouts } from './checkouts/application-checkouts';
import { ApplicationSessions } from './sessions/application-sessions';
import { ApplicationHeader } from './header/application-header';
import { Button } from '@polo/common/components/elements/button/button';
import { CubeIcon } from '@polo/common/components/elements/icons/cube/cube-icon';
import { ApplicationNotifications } from './notifications/application-notifications';

type TProps = {
    sessions   : ISession[] | undefined;
    failures   : TFailuresByApplication[string] | undefined;
    application: IApplication;

    moreThanOneApplication?: boolean;
    onApplicationsSelectorClick: () => void;
}

export const Application = (props: TProps) => {

    const [newSessionCheckout, setNewSessionCheckout] = useState<string>("")
    const { notify, dismiss } = useNotification();
    const { create } = useSessionActions();
    const navigate = useNavigate();

    const onCheckoutChange = (value: string) => setNewSessionCheckout(value);

    const submitSessionCreation = async (checkout: string) => {
        if (!checkout) return;
        checkout = checkout.trim();
        if (checkout) {
            const newSession = await create(props.application.configuration.name, checkout);
            if (newSession.result === APIRequestResult.SUCCEEDED) {
                onSessionFailure(newSession.payload.uuid, session => {
                    notify(buildFailedNotification(session, notification => {
                        dismiss(notification.uuid);
                        navigate(`/_polo_/session/failing/${session.uuid}`);
                    }));
                });

                navigate(`/_polo_/session/${newSession.payload.uuid}/`);
            } else {
                notify({
                    text: 'Could not create new session.\n' + newSession.reason,
                    type: NotificationType.ERROR
                });
            }
        }
    }

    return <div className={`
        px-0
        mx-auto
        font-quicksand
        application`}>

        <ApplicationNotifications application={props.application} />
        <div className="hidden lg:block">
            <ApplicationHeader
                name={props.application.configuration.name}
                filename={props.application.filename}
                failures={props.failures} />
        </div>
        <div className="lg:hidden">
            <ApplicationHeader
                name={props.application.configuration.name}
                filename={props.application.filename}
                failures={props.failures}
                showApplicationSelector={props.moreThanOneApplication}
                onApplicationsSelectorClick={props.onApplicationsSelectorClick} />
        </div>


        {props.sessions && props.sessions.length > 0 && <div className="py-4">
            <ApplicationSessions sessions={props.sessions} />
        </div>}

        {Object.keys(props.application.branchesMap ?? {}).length > 0 && <div className="py-4">
            <ApplicationCheckouts
                branches={props.application.branchesMap}
                tags={props.application.tagsMap}
                onSessionCreationSubmission={submitSessionCreation} />
        </div>}

        <div className="mt-7 mb-0 flex justify-center">
            <div className="min-w-9/12 h-1 border-b border-gray-300 dark:border-gray-500"></div>
        </div>

        <div className="flex my-4 py-4 px-2 lg:px-6 flex-col">
            <span className="text-sm text-gray-500 opacity-80 mb-2">
                Or write down the commit you want to build.
            </span>
            <div className="flex items-center __input-container">
                <input
                    className=""
                    type="text"
                    placeholder="Commit, branch or tag"
                    value={newSessionCheckout}
                    onChange={e => onCheckoutChange(e.target.value)}
                    onKeyUp={e => e.key === 'Enter' && submitSessionCreation(newSessionCheckout)} />
                <Button
                    success
                    small
                    onClick={() => submitSessionCreation(newSessionCheckout)}
                    label="Create"
                    icon={<CubeIcon />} />
            </div>
        </div>
    </div>;
}
