import {
    IconAlertTriangle, IconArrowRight, IconArrowUpRight, IconArrowsExchange, IconBox, IconBrandGit, IconCheck,
    IconChevronDown, IconChevronUp, IconClipboard, IconClockOff, IconCode, IconDots, IconEye, IconFileText,
    IconGitBranch, IconGitCommit, IconGitCompare, IconGitFork, IconGitMerge, IconHistory, IconLink, IconLoader2,
    IconLogin, IconLogout, IconMessage, IconMoodEmpty, IconRefresh, IconSelector, IconShare2, IconTag, IconTrash, IconX,
    IconLayoutSidebarLeftCollapse, IconLayoutSidebarLeftExpand, IconLayoutGrid, IconChartDots, IconPlug, IconSettings,
    IconUsers, IconKey, IconShield, IconHelpCircle, IconArrowDown, IconArrowLeft, IconChevronRight, IconClock, IconFold,
    IconSearch, IconTextWrap, IconPlayerPause, IconExternalLink, IconEyeOff, IconAlertCircle, IconUser, IconLock, IconServer, IconArrowUp, IconHome, IconInfoCircle, IconPlus, IconPlayerPlay, IconPlayerStop, IconWash, IconAdjustmentsHorizontal, IconCopy, IconDeviceFloppy, IconFilter, IconFolder, IconApps, IconServerCog, IconCircleCheck, IconDeviceDesktop, IconDeviceLaptop, IconDeviceMobile, IconTool, IconUserCheck, IconUserOff, IconUserPlus,
    IconStack2, IconAppWindow, IconArrowDownRight, IconArrowBackUp, IconMinus, IconWand, IconRegex, IconSitemap, type Icon,
} from '@tabler/icons-react';
import React from 'react';

// Tabler icons, as in the design
export type TIcon = Icon;
export {
    IconAlertTriangle, IconArrowRight, IconArrowUpRight, IconArrowsExchange, IconBox, IconBrandGit, IconCheck,
    IconChevronDown, IconChevronUp, IconClipboard, IconClockOff, IconCode, IconDots, IconEye, IconFileText,
    IconGitBranch, IconGitCommit, IconGitCompare, IconGitFork, IconGitMerge, IconHistory, IconLink, IconLoader2,
    IconLogin, IconLogout, IconMessage, IconMoodEmpty, IconRefresh, IconSelector, IconShare2, IconTag, IconTrash, IconX,
    IconLayoutSidebarLeftCollapse, IconLayoutSidebarLeftExpand, IconLayoutGrid, IconChartDots, IconPlug, IconSettings,
    IconUsers, IconKey, IconShield, IconHelpCircle, IconArrowDown, IconArrowLeft, IconChevronRight, IconClock, IconFold,
    IconSearch, IconTextWrap, IconPlayerPause, IconExternalLink, IconEyeOff, IconAlertCircle, IconUser, IconLock, IconServer,
    IconArrowUp, IconHome, IconInfoCircle, IconPlus, IconPlayerPlay, IconPlayerStop, IconWash, IconAdjustmentsHorizontal, IconCopy, IconDeviceFloppy, IconFilter, IconFolder, IconApps, IconServerCog,
    IconCircleCheck, IconDeviceDesktop, IconDeviceLaptop, IconDeviceMobile, IconTool, IconUserCheck, IconUserOff, IconUserPlus,
    IconStack2, IconAppWindow, IconArrowDownRight, IconArrowBackUp, IconMinus, IconWand, IconRegex, IconSitemap,
};

/** The Polo mark: a mountain line */
export const PoloMark = ({ width = 28 }: { width?: number }) =>
    <svg width={width} height={Math.round(width * 17 / 28)} viewBox="0 0 46 28" style={{ flex: 'none' }} aria-hidden="true">
        <polygon points="0,27 10,13 13,17 19,6 24,14 29,9 35,17 39,12 46,22 41,20 35,24 30,18 25,24 19,16 14,26 10,20 5,27" fill="#f6f4f6" />
    </svg>;
