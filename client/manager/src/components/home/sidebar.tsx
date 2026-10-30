import React, { useState } from 'react';
import { Link } from 'react-router-dom';
import { IMe } from '@polo/common/state/me';
import {
    IconApps, IconGitBranch, IconKey, IconLayoutSidebarLeftCollapse, IconLayoutSidebarLeftExpand, IconLogout, IconServerCog, IconUsers, PoloMark, TIcon,
} from './icons';
import { initials } from './model';

const collapsedKey = 'polo-home-nav';

/** Where the sidebar leads (the administration is for admins) */
export type TNavPlace = 'sessions' | 'applications' | 'server' | 'users' | 'access' | 'account';

type TItem = { place: TNavPlace; icon: TIcon; label: string; to: string };

const main: TItem[] = [{ place: 'sessions', icon: IconGitBranch, label: 'Sessions', to: '/_polo_/' }];
const administration: TItem[] = [
    { place: 'applications', icon: IconApps, label: 'Applications', to: '/_polo_/admin/applications' },
    { place: 'server', icon: IconServerCog, label: 'Server', to: '/_polo_/admin/server' },
    { place: 'users', icon: IconUsers, label: 'Users', to: '/_polo_/admin/users' },
    { place: 'access', icon: IconKey, label: 'Access', to: '/_polo_/admin/access' },
];

/** Sidebar is the navigation of the manager (design: Polo Admin Applications): the sessions, and the administration for admins */
export const Sidebar = ({ me, active }: { me: IMe | null; active: TNavPlace }) => {
    const [wide, setWide] = useState(() => {
        try {
            return localStorage.getItem(collapsedKey) !== '0';
        } catch {
            return true;
        }
    });
    const toggle = () => {
        setWide(!wide);
        try {
            localStorage.setItem(collapsedKey, wide ? '0' : '1');
        } catch {
            // Not remembered, that is all
        }
    };
    const item = ({ place, icon: Icon, label, to }: TItem) =>
        <Link key={place} to={to} title={label} className={`ph-nav-item ${place === active ? '--active' : ''}`}>
            <Icon className="icon" />{wide && <span>{label}</span>}
        </Link>;

    return <nav className={`ph-nav ${wide ? '' : '--narrow'}`} data-screen-label="Sidebar">
        <Link className="ph-nav-logo" to="/_polo_/" aria-label="Polo">
            <PoloMark />
            {wide && <span className="ph-wordmark">POLO</span>}
        </Link>
        <div className="ph-nav-scroll">
            <div className="ph-nav-group">{main.map(item)}</div>
            {me?.role === 'admin' && <div className="ph-nav-group">
                {wide ? <span className="ph-nav-label ph-eyebrow">Administration</span> : <span className="ph-nav-sep" />}
                {administration.map(item)}
            </div>}
        </div>
        <div className="ph-nav-foot">
            {me && <div className="ph-nav-user">
                <Link className="ph-avatar ph-nav-avatar" to="/_polo_/account" title={`${me.name} · ${me.role}: your account`}>{initials(me.name)}</Link>
                {wide && <>
                    <Link className={`ph-user-text ph-nav-account ${active === 'account' ? '--active' : ''}`} to="/_polo_/account">
                        <span className="ph-user-name">{me.name}</span><span className="ph-user-role">{me.role}</span>
                    </Link>
                    <a className="ph-square-btn" href="/_polo_/auth/logout" title="Sign out"><IconLogout size={17} /></a>
                </>}
            </div>}
            <button className="ph-nav-item ph-nav-toggle" onClick={toggle} title={wide ? 'Collapse sidebar' : 'Expand sidebar'}>
                {wide ? <IconLayoutSidebarLeftCollapse className="icon" /> : <IconLayoutSidebarLeftExpand className="icon" />}
                {wide && <span>Collapse</span>}
            </button>
        </div>
    </nav>;
};
