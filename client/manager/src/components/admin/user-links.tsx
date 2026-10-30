import React from 'react';
import { IMe } from '@polo/common/state/me';
import { IconLogout, IconUsers } from '../home/icons';
import { initials } from '../home/model';

/** UserLinks are the links of who is signed in, where there is no sidebar: the users (admins), their account, the sign-out */
export const UserLinks = ({ me }: { me: IMe }) => <>
    {me.role === 'admin' && <a className="ph-square-btn" href="/_polo_/admin/users" title="Users"><IconUsers size={17} /></a>}
    <a className="ph-avatar ad-avatar" href="/_polo_/account" title={`${me.name} · ${me.role}: your account`}>{initials(me.name)}</a>
    <a className="ph-square-btn" href="/_polo_/auth/logout" title="Sign out"><IconLogout size={17} /></a>
</>;
