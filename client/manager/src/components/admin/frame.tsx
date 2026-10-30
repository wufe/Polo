import React from 'react';
import { IMe } from '@polo/common/state/me';
import { IconArrowLeft, IconLogout, IconUsers, PoloMark } from '../home/icons';
import { initials } from '../home/model';

/** Frame is the pages of the account and of the users: Polo's top bar, back to the manager, and the content */
export const Frame = ({ title, me, children }: { title: string; me: IMe | undefined; children: React.ReactNode }) =>
    <div className="ph" data-screen-label={title}>
        <div className="ph-main">
            <div className="ph-top">
                <a className="ph-brand" href="/_polo_/" aria-label="Polo"><PoloMark /><span className="ph-wordmark">POLO</span></a>
                <span className="ph-vsep" />
                <a className="ph-text-btn" href="/_polo_/"><IconArrowLeft size={15} />Sessions</a>
                <span className="ad-spacer" />
                {me && <UserLinks me={me} />}
            </div>
            <div className="ph-content">
                {children}
                <a className="ph-powered" target="_blank" rel="noreferrer" href="https://github.com/wufe/polo">Powered by&nbsp;<b>@wufe/polo</b></a>
            </div>
        </div>
    </div>;

/** UserLinks are the links of who is signed in: the users (admins), their account, the sign-out */
export const UserLinks = ({ me }: { me: IMe }) => <>
    {me.role === 'admin' && <a className="ph-square-btn" href="/_polo_/admin" title="Users"><IconUsers size={17} /></a>}
    <a className="ph-avatar ad-avatar" href="/_polo_/account" title={`${me.name} · ${me.role}: your account`}>{initials(me.name)}</a>
    <a className="ph-square-btn" href="/_polo_/auth/logout" title="Sign out"><IconLogout size={17} /></a>
</>;
