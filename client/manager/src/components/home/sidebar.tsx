import React, { useState } from 'react';
import { IMe } from '@polo/common/state/me';
import {
    IconChartDots, IconGitBranch, IconHelpCircle, IconKey, IconLayoutGrid, IconLayoutSidebarLeftCollapse,
    IconLayoutSidebarLeftExpand, IconLogout, IconPlug, IconSettings, IconShield, IconUsers, PoloMark, TIcon,
} from './icons';
import { initials } from './model';

const collapsedKey = 'polo-home-nav';

// Only Sessions exists: the other entries hold the places of the sections to come (as in the design)
const main: [TIcon, string][] = [[IconGitBranch, 'Sessions'], [IconLayoutGrid, 'Lorem ipsum'], [IconChartDots, 'Dolor sit'], [IconPlug, 'Amet consectetur']];
const administration: [TIcon, string][] = [[IconSettings, 'Adipiscing elit'], [IconUsers, 'Sed do eiusmod'], [IconKey, 'Tempor incididunt'], [IconShield, 'Ut labore']];
const foot: [TIcon, string][] = [[IconHelpCircle, 'Magna aliqua']];

/** Sidebar is the navigation of the manager, shown with ?sidebar while the other sections do not exist */
export const Sidebar = ({ me }: { me: IMe | null }) => {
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
    const item = ([Icon, label]: [TIcon, string]) =>
        <button key={label} title={label} className={`ph-nav-item ${label === 'Sessions' ? '--active' : ''}`}>
            <Icon className="icon" />{wide && <span>{label}</span>}
        </button>;

    return <nav className={`ph-nav ${wide ? '' : '--narrow'}`} data-screen-label="Sidebar">
        <a className="ph-nav-logo" href="/_polo_/?sidebar" aria-label="Polo">
            <PoloMark />
            {wide && <span className="ph-wordmark">POLO</span>}
        </a>
        <div className="ph-nav-scroll">
            <div className="ph-nav-group">{main.map(item)}</div>
            <div className="ph-nav-group">
                {wide ? <span className="ph-nav-label ph-eyebrow">Administration</span> : <span className="ph-nav-sep" />}
                {administration.map(item)}
            </div>
        </div>
        <div className="ph-nav-foot">
            {foot.map(item)}
            {me && <div className="ph-nav-user">
                <span className="ph-avatar" title={`${me.name} · ${me.role}`}>{initials(me.name)}</span>
                {wide && <>
                    <span className="ph-user-text"><span className="ph-user-name">{me.name}</span><span className="ph-user-role">{me.role}</span></span>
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
