import React from 'react';
import { IMe } from '@polo/common/state/me';
import { IconChevronRight } from '../home/icons';
import { Sidebar, TNavPlace } from '../home/sidebar';

/**
 * Frame is the pages of the administration and of the account (design: Polo Admin Applications): the
 * sidebar, a bar with where the page is, and its content
 */
export const Frame = ({ title, section, place, me, aside, children }: {
    title: string; section?: string; place: TNavPlace; me: IMe | undefined; aside?: React.ReactNode; children: React.ReactNode;
}) =>
    <div className="ph" data-screen-label={title}>
        <Sidebar me={me ?? null} active={place} />
        <div className="ph-main">
            <div className="ph-top ad-top">
                <span className="ad-crumbs">
                    {section && <><span className="ad-crumb">{section}</span><IconChevronRight className="icon" /></>}
                    <span className="ad-crumb --here">{title}</span>
                </span>
                <span className="ad-spacer" />
                {aside}
            </div>
            <div className="ph-content">
                {children}
                <a className="ph-powered" target="_blank" rel="noreferrer" href="https://github.com/wufe/polo">Powered by&nbsp;<b>@wufe/polo</b></a>
            </div>
        </div>
    </div>;

/** UserLinks are the links of who is signed in, where there is no sidebar: their account, the sign-out */
export { UserLinks } from './user-links';
